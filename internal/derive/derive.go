// Package derive keeps each vehicle's trips and charges up to date from its stored
// snapshots: incrementally after a collector pass, or rebuilt from the whole history.
//
// Both paths run the same pure detection (core.Derive) and replace the events they
// recompute, in one transaction: running either any number of times never duplicates
// an event.
package derive

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"runsten/internal/core"
)

// Snapshot is a stored raw response.
type Snapshot struct {
	Kind      core.Kind
	FetchedAt time.Time
	CheckedAt time.Time
	Payload   []byte
}

// Store reads the snapshots and stores the derived events.
type Store interface {
	// DerivationCursor returns where the vehicle's derivation resumes; zero if it never ran.
	DerivationCursor(ctx context.Context, accountID, vehicleID string) (core.Cursor, error)
	// SnapshotsSince returns, oldest first, the snapshots of the kinds fetched after from, and the latest
	// one of each kind fetched at or before it (the one still valid at from).
	SnapshotsSince(ctx context.Context, accountID, vehicleID string, from time.Time, kinds []core.Kind) ([]Snapshot, error)
	// SnapshotsBetween returns, oldest first and at most limit of them, the snapshots of
	// the kinds read within [from, to]: fetched in it, or fetched before and read again,
	// unchanged, at from or later.
	SnapshotsBetween(ctx context.Context, accountID, vehicleID string, from, to time.Time, kinds []core.Kind, limit int) ([]Snapshot, error)
	// SnapshotsIn returns, for each of the intervals, the latest snapshot of each kind read
	// within it: fetched before its To and read again, unchanged, at or after its From.
	// The result has one slice per interval, oldest first; each interval walks the primary
	// key, never the vehicle's whole history.
	SnapshotsIn(ctx context.Context, accountID, vehicleID string, kinds []core.Kind, intervals []core.Interval) ([][]Snapshot, error)
	// SnapshotsWithin returns, oldest first and at most limit of them, the snapshots of the
	// kinds fetched within the intervals (after From, until To): in each interval, the
	// first of each kind in each step from its start.
	SnapshotsWithin(ctx context.Context, accountID, vehicleID string, kinds []core.Kind, intervals []core.Interval, step time.Duration, limit int) ([]Snapshot, error)
	// SaveDerivation replaces the events detected after the given time with those of res
	// and records res.Cursor, atomically.
	SaveDerivation(ctx context.Context, accountID, vehicleID string, after time.Time, res core.Result) error
	// SaveChargeSessions records the charging sessions the vehicle's maker recorded,
	// as source reads them: a session already recorded, by its start, is replaced. A
	// session recorded for the first time that ended at or before the vehicle's first
	// snapshot, which no derived charge can hold, is imported as a charge
	// (core.ChargeSession.Imported, on capacity), in the same transaction: the month a
	// maker keeps is the owner's from the connection, and an import deleted since is not
	// brought back.
	SaveChargeSessions(ctx context.Context, accountID, vehicleID, source string, sessions []core.ChargeSession,
		capacity core.Value[core.Capacity]) error
}

// Normalizer reads the stored responses of the sources it knows into snapshots. derive
// does not know their formats: the binary provides one per source (Sources).
type Normalizer interface {
	// Kinds returns the kinds of response the derivation reads.
	Kinds() []core.Kind
	// EnergyKinds returns those holding the energy state: the state of charge, the range
	// and the charging power.
	EnergyKinds() []core.Kind
	// StateKinds returns the kinds of response the current state reads beyond Kinds,
	// which the derivation leaves out: each of their responses would be one more reading
	// that may reveal an event, and move its detection on a rebuild (the doors and
	// windows a source tells apart).
	StateKinds() []core.Kind
	// Normalize reads a stored response of kind k.
	Normalize(k core.Kind, raw []byte) (core.Snapshot, error)
	// HealthKinds returns the kinds of response holding the vehicle's health: its tyres,
	// its service and its warnings, which the derivation does not read.
	HealthKinds() []core.Kind
	// NormalizeHealth reads a stored response of kind k into a health reading.
	NormalizeHealth(k core.Kind, raw []byte) (core.Health, error)
	// SleepKinds returns the kinds of response telling whether the vehicle sleeps
	// (core.FieldSleep), read by Normalize; none for a source that does not tell it.
	SleepKinds() []core.Kind
	// ClimateKinds returns the kinds of response telling whether the climate runs
	// (core.Climate's On or Preconditioning), read by Normalize; none for a source that
	// does not tell it.
	ClimateKinds() []core.Kind
}

// SessionNormalizer is a Normalizer of a source whose maker records the charging
// sessions (a BMW's chargingHistory), which the derivation records beside the events.
type SessionNormalizer interface {
	// SessionKinds returns the kinds of response holding the sessions.
	SessionKinds() []core.Kind
	// NormalizeSessions reads a stored response of kind k into sessions.
	NormalizeSessions(k core.Kind, raw []byte) ([]core.ChargeSession, error)
}

// FreezingNormalizer is a Normalizer of a source that may freeze: it returns the
// vehicle's last send, and the vehicle may drive without sending (it sends as it parks
// or charges), the source returning the same send all along (core.Record.MayFreeze).
type FreezingNormalizer interface {
	// MayFreeze reports whether the readings of source may freeze.
	MayFreeze(source string) bool
}

// mayFreeze reports whether n declares that the readings of source may freeze.
func mayFreeze(n Normalizer, source string) bool {
	f, ok := n.(FreezingNormalizer)
	return ok && f.MayFreeze(source)
}

// Sources returns a Normalizer of the responses of every source norms knows, each read
// by the one whose kinds hold its source (core.Kind.Source): a vehicle read through
// several sources, or another than Volvo, is derived from all its readings. A source
// two of them know is read by the first.
func Sources(norms ...Normalizer) Normalizer {
	s := sources{norms: norms, bySource: map[string]int{}}
	for i, n := range norms {
		for _, k := range n.Kinds() {
			if _, ok := s.bySource[k.Source]; !ok {
				s.bySource[k.Source] = i
			}
		}
	}
	return s
}

type sources struct {
	norms    []Normalizer
	bySource map[string]int // the index of the one that reads it, by source
}

func (s sources) Kinds() []core.Kind { return s.kinds(Normalizer.Kinds) }

func (s sources) EnergyKinds() []core.Kind { return s.kinds(Normalizer.EnergyKinds) }

func (s sources) StateKinds() []core.Kind { return s.kinds(Normalizer.StateKinds) }

func (s sources) HealthKinds() []core.Kind { return s.kinds(Normalizer.HealthKinds) }

func (s sources) SleepKinds() []core.Kind { return s.kinds(Normalizer.SleepKinds) }

func (s sources) ClimateKinds() []core.Kind { return s.kinds(Normalizer.ClimateKinds) }

func (s sources) SessionKinds() []core.Kind { return s.kinds(sessionKinds) }

// sessionKinds are n's SessionKinds; none when it reads no session.
func sessionKinds(n Normalizer) []core.Kind {
	if sn, ok := n.(SessionNormalizer); ok {
		return sn.SessionKinds()
	}
	return nil
}

func (s sources) MayFreeze(source string) bool {
	i, ok := s.bySource[source]
	return ok && mayFreeze(s.norms[i], source)
}

func (s sources) NormalizeSessions(k core.Kind, raw []byte) ([]core.ChargeSession, error) {
	i, ok := s.bySource[k.Source]
	if !ok {
		return nil, fmt.Errorf("normalize sessions: unknown source %q", k.Source)
	}
	sn, ok := s.norms[i].(SessionNormalizer)
	if !ok {
		return nil, nil
	}
	return sn.NormalizeSessions(k, raw) //nolint:wrapcheck // the source's, which names it
}

func (s sources) kinds(of func(Normalizer) []core.Kind) []core.Kind {
	var out []core.Kind
	for i, n := range s.norms {
		for _, k := range of(n) {
			if s.bySource[k.Source] == i {
				out = append(out, k)
			}
		}
	}
	return out
}

func (s sources) Normalize(k core.Kind, raw []byte) (core.Snapshot, error) {
	i, ok := s.bySource[k.Source]
	if !ok {
		return core.Snapshot{}, fmt.Errorf("normalize: unknown source %q", k.Source)
	}
	return s.norms[i].Normalize(k, raw) //nolint:wrapcheck // the source's, which names it
}

func (s sources) NormalizeHealth(k core.Kind, raw []byte) (core.Health, error) {
	i, ok := s.bySource[k.Source]
	if !ok {
		return core.Health{}, fmt.Errorf("normalize health: unknown source %q", k.Source)
	}
	return s.norms[i].NormalizeHealth(k, raw) //nolint:wrapcheck // the source's, which names it
}

// Capacities gives the net battery capacity of each vehicle, for core.CapacityCatalogNet.
// derive does not know where it comes from (the catalog of the variants): the binary
// provides it.
type Capacities interface {
	// NetCapacity returns the vehicle's; nil when none can be known.
	NetCapacity(ctx context.Context, accountID, vehicleID string) (core.NetCapacity, error)
}

// Deriver derives the events of a vehicle.
type Deriver struct {
	st   Store
	norm Normalizer
	p    core.Params
	caps Capacities
	log  *slog.Logger
}

// New creates a Deriver reading the snapshots norm knows. Without caps, every energy
// rests on the vendor's capacity: a Deriver that only reads the current state needs none.
func New(st Store, norm Normalizer, p core.Params, caps Capacities, log *slog.Logger) *Deriver {
	return &Deriver{st: st, norm: norm, p: p, caps: caps, log: log}
}

// Update derives the events detected since the vehicle's cursor.
func (d *Deriver) Update(ctx context.Context, accountID, vehicleID string) error {
	_, err := d.UpdateResult(ctx, accountID, vehicleID)
	return err
}

// UpdateResult is Update, which returns what it derived: the events detected since the
// cursor, ended or still open, for a caller that tells of them (the notifications).
func (d *Deriver) UpdateResult(ctx context.Context, accountID, vehicleID string) (core.Result, error) {
	c, err := d.st.DerivationCursor(ctx, accountID, vehicleID)
	if err != nil {
		return core.Result{}, fmt.Errorf("derivation cursor: %w", err)
	}
	return d.run(ctx, accountID, vehicleID, c)
}

// Rebuild derives the vehicle's events from its whole history, replacing all of them.
func (d *Deriver) Rebuild(ctx context.Context, accountID, vehicleID string) (core.Result, error) {
	return d.run(ctx, accountID, vehicleID, core.Cursor{})
}

// RebuildWith is Rebuild with the vehicle's net capacity given by the caller, as it gives
// it to InProgress: for a caller that knows it (the API, from the catalog) and has no
// Capacities of its own.
func (d *Deriver) RebuildWith(ctx context.Context, accountID, vehicleID string, net core.NetCapacity) (core.Result, error) {
	return d.derive(ctx, accountID, vehicleID, core.Cursor{}, net)
}

// Current returns the vehicle's latest known values, from the latest snapshot of each
// endpoint fetched at or before at.
func (d *Deriver) Current(ctx context.Context, accountID, vehicleID string, at time.Time) (core.Current, error) {
	snaps, err := d.st.SnapshotsSince(ctx, accountID, vehicleID, at, append(d.norm.Kinds(), d.norm.StateKinds()...))
	if err != nil {
		return core.Current{}, fmt.Errorf("snapshots: %w", err)
	}
	records := d.normalize(vehicleID, snaps)
	// Those fetched after at are returned too: at is in the past.
	records = slices.DeleteFunc(records, func(r core.Record) bool { return r.FetchedAt.After(at) })
	return core.Latest(records), nil
}

// CurrentIn returns, for each of the intervals, the vehicle's latest known values within
// it, from the latest snapshot of each endpoint read in it: a value of a month, say. An
// interval without a reading gives an empty state.
func (d *Deriver) CurrentIn(ctx context.Context, accountID, vehicleID string, intervals []core.Interval) ([]core.Current, error) {
	snaps, err := d.st.SnapshotsIn(ctx, accountID, vehicleID, d.norm.Kinds(), intervals)
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	out := make([]core.Current, len(intervals))
	for i, ss := range snaps {
		out[i] = core.Latest(d.normalize(vehicleID, ss))
	}
	return out, nil
}

// OpenSince returns since when the vehicle stands parked and open (core.OpenSince), from
// the snapshots fetched after from and the latest before it of each endpoint: a run that
// started before from is said to start at the latest reading before it, which is enough
// to tell that it lasts since from.
func (d *Deriver) OpenSince(ctx context.Context, accountID, vehicleID string, from time.Time) (time.Time, error) {
	snaps, err := d.st.SnapshotsSince(ctx, accountID, vehicleID, from, append(d.norm.Kinds(), d.norm.StateKinds()...))
	if err != nil {
		return time.Time{}, fmt.Errorf("snapshots: %w", err)
	}
	return core.OpenSince(d.normalize(vehicleID, snaps)), nil
}

// Records returns the vehicle's records since from, as OpenSince reads them: those of the
// snapshots fetched after from, with the latest before it of each endpoint, the doors and
// windows included. The rules of the vehicle's state (core.LowSince, core.NotCharged) read
// them.
func (d *Deriver) Records(ctx context.Context, accountID, vehicleID string, from time.Time) ([]core.Record, error) {
	snaps, err := d.st.SnapshotsSince(ctx, accountID, vehicleID, from, append(d.norm.Kinds(), d.norm.StateKinds()...))
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	return d.normalize(vehicleID, snaps), nil
}

// lowStep is the window LowSince reads the history in, and lowLimit the most responses
// it reads at once: six hours of a vehicle read every minute while awake are a few hundred
// responses of each energy kind. A window that holds more is halved.
const (
	lowStep  = 6 * time.Hour
	lowLimit = 5000
)

// LowSince returns since when the vehicle's state of charge stands under threshold
// (core.LowSince) at its readings up to at, looked for back to from; zero when its latest
// reading is not under it. It walks back from at in windows of lowStep, reading only the
// energy and state kinds, and stops at the first window that holds a reading at or above threshold:
// the episode usually began hours ago, and the whole look-back would be every response of
// weeks, read at once.
func (d *Deriver) LowSince(ctx context.Context, accountID, vehicleID string, from, at time.Time, threshold float64) (time.Time, error) {
	var since time.Time
	// The energy kinds, and those refreshing the current state (a car's cached response
	// while it sleeps): the state of charge the alert is evaluated on.
	kinds := slices.Concat(d.norm.EnergyKinds(), d.norm.StateKinds())
	step := lowStep
	for to := at; to.After(from); {
		start := to.Add(-step)
		if start.Before(from) {
			start = from
		}
		snaps, err := d.st.SnapshotsBetween(ctx, accountID, vehicleID, start, to, kinds, lowLimit)
		if err != nil {
			return time.Time{}, fmt.Errorf("snapshots: %w", err)
		}
		if len(snaps) >= lowLimit {
			if to.Sub(start) > time.Minute {
				step = to.Sub(start) / 2 // the latest responses were left out: a narrower window
				continue
			}
			d.log.Warn("battery-low history: a minute holds more responses than are read at once", "vehicle", vehicleID,
				"to", to, "limit", lowLimit)
		}
		records := d.normalize(vehicleID, snaps)
		s, rose := core.LowRun(records, threshold)
		switch {
		case rose && s.IsZero(): // at or above it at the window's end: the episode began after
			return since, nil
		case rose: // it fell under it within the window
			return s, nil
		case !s.IsZero():
			since = s
		}
		// Each window ends where the one after it starts: a response still read at a
		// window's start is in it, whenever it was first read. A window narrowed widens back
		// by halves: the responses just before it are likely as many.
		to, step = start, min(2*step, lowStep)
	}
	return since, nil
}

// InProgress returns the charge still open at the vehicle's latest reading, if any: the
// derivation replayed from the vehicle's cursor, as Update would, nothing saved. net is
// the vehicle's net capacity, as Capacities would give it; nil when it is unknown.
func (d *Deriver) InProgress(ctx context.Context, accountID, vehicleID string, net core.NetCapacity) (core.Value[core.ChargeInProgress], error) {
	c, err := d.st.DerivationCursor(ctx, accountID, vehicleID)
	if err != nil {
		return core.Value[core.ChargeInProgress]{}, fmt.Errorf("derivation cursor: %w", err)
	}
	records, err := d.records(ctx, accountID, vehicleID, c.From)
	if err != nil {
		return core.Value[core.ChargeInProgress]{}, err
	}
	return core.Derive(records, c, d.p, net).InProgress, nil
}

// Readings returns, oldest first and at most limit of them, the vehicle's energy states
// (its state of charge, range and charging power) read within [from, to]: the records
// of each kind follow each other, each valid from its FetchedAt to its CheckedAt.
func (d *Deriver) Readings(ctx context.Context, accountID, vehicleID string, from, to time.Time, limit int) ([]core.Record, error) {
	snaps, err := d.st.SnapshotsBetween(ctx, accountID, vehicleID, from, to, d.norm.EnergyKinds(), limit)
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	return d.normalize(vehicleID, snaps), nil
}

// SleepReadings returns, oldest first and at most limit of them, the responses telling
// whether the vehicle sleeps read within [from, to], each valid from its FetchedAt to its
// CheckedAt; none for a source that does not tell it.
func (d *Deriver) SleepReadings(ctx context.Context, accountID, vehicleID string, from, to time.Time, limit int) ([]core.Record, error) {
	kinds := d.norm.SleepKinds()
	if len(kinds) == 0 {
		return nil, nil
	}
	snaps, err := d.st.SnapshotsBetween(ctx, accountID, vehicleID, from, to, kinds, limit)
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	return d.normalize(vehicleID, snaps), nil
}

// climateStep is the time between two responses telling the climate that ClimateReadings
// reads: a Tesla awake is read every minute, and a climate kept on for hours is seen in any
// of them. Assumption: a climate that runs less than this is no night spent in the car.
const climateStep = 15 * time.Minute

// ClimateReadings returns, oldest first and at most limit of them, the responses telling
// whether the climate runs fetched within the intervals, one of each kind every
// climateStep; none for a source that does not tell it.
func (d *Deriver) ClimateReadings(ctx context.Context, accountID, vehicleID string, intervals []core.Interval, limit int) ([]core.Record, error) {
	kinds := d.norm.ClimateKinds()
	if len(kinds) == 0 || len(intervals) == 0 {
		return nil, nil
	}
	snaps, err := d.st.SnapshotsWithin(ctx, accountID, vehicleID, kinds, intervals, climateStep, limit)
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	return d.normalize(vehicleID, snaps), nil
}

// Health returns the vehicle's latest known health, from the latest response of each
// of its kinds fetched at or before at.
func (d *Deriver) Health(ctx context.Context, accountID, vehicleID string, at time.Time) (core.CurrentHealth, error) {
	snaps, err := d.st.SnapshotsSince(ctx, accountID, vehicleID, at, d.norm.HealthKinds())
	if err != nil {
		return core.CurrentHealth{}, fmt.Errorf("snapshots: %w", err)
	}
	// Those fetched after at are returned too: at is in the past.
	snaps = slices.DeleteFunc(snaps, func(s Snapshot) bool { return s.FetchedAt.After(at) })
	return core.LatestHealth(d.normalizeHealth(vehicleID, snaps)), nil
}

// HealthReadings returns, oldest first and at most limit of them, the vehicle's health
// read within [from, to], each record valid from its FetchedAt to its CheckedAt.
func (d *Deriver) HealthReadings(ctx context.Context, accountID, vehicleID string, from, to time.Time, limit int) ([]core.HealthRecord, error) {
	snaps, err := d.st.SnapshotsBetween(ctx, accountID, vehicleID, from, to, d.norm.HealthKinds(), limit)
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	return d.normalizeHealth(vehicleID, snaps), nil
}

func (d *Deriver) run(ctx context.Context, accountID, vehicleID string, c core.Cursor) (core.Result, error) {
	var net core.NetCapacity
	if d.caps != nil {
		var err error
		if net, err = d.caps.NetCapacity(ctx, accountID, vehicleID); err != nil {
			return core.Result{}, fmt.Errorf("net capacity: %w", err)
		}
	}
	return d.derive(ctx, accountID, vehicleID, c, net)
}

func (d *Deriver) derive(ctx context.Context, accountID, vehicleID string, c core.Cursor, net core.NetCapacity) (core.Result, error) {
	records, err := d.records(ctx, accountID, vehicleID, c.From)
	if err != nil {
		return core.Result{}, err
	}
	// The sessions first: saved after the events, a failure would leave the cursor
	// advanced past the responses that hold them, never read again but by a rebuild.
	if err := d.sessions(ctx, accountID, vehicleID, c.From, core.CapacityOf(core.Latest(records).Snapshot, d.p, net)); err != nil {
		return core.Result{}, err
	}
	res := core.Derive(records, c, d.p, net)
	if err := d.st.SaveDerivation(ctx, accountID, vehicleID, c.Settled, res); err != nil {
		return core.Result{}, fmt.Errorf("save events: %w", err)
	}
	return res, nil
}

// sessions records the charging sessions of the responses fetched after from, and of
// the latest one of each kind fetched at or before it: a response holds the sessions of
// the last days (30 for a BMW), so that one more read of it changes nothing, and a
// rebuild records them all again. Those imported as charges rest on capacity, the
// vehicle's at its latest readings.
func (d *Deriver) sessions(ctx context.Context, accountID, vehicleID string, from time.Time, capacity core.Value[core.Capacity]) error {
	sn, ok := d.norm.(SessionNormalizer)
	if !ok {
		return nil
	}
	kinds := sn.SessionKinds()
	if len(kinds) == 0 {
		return nil
	}
	snaps, err := d.st.SnapshotsSince(ctx, accountID, vehicleID, from, kinds)
	if err != nil {
		return fmt.Errorf("snapshots: %w", err)
	}
	bySource := map[string][]core.ChargeSession{}
	var sources []string
	for _, s := range snaps {
		got, err := sn.NormalizeSessions(s.Kind, s.Payload)
		if err != nil {
			d.log.Warn("unreadable snapshot", "vehicle", vehicleID, "source", s.Kind.Source, "endpoint", s.Kind.Endpoint,
				"fetched_at", s.FetchedAt, "err", err)
			continue
		}
		if _, seen := bySource[s.Kind.Source]; !seen {
			sources = append(sources, s.Kind.Source)
		}
		// Oldest response first: a later one replaces what an earlier one said.
		bySource[s.Kind.Source] = append(bySource[s.Kind.Source], got...)
	}
	for _, src := range sources {
		if err := d.st.SaveChargeSessions(ctx, accountID, vehicleID, src, bySource[src], capacity); err != nil {
			return fmt.Errorf("save charge sessions: %w", err)
		}
	}
	return nil
}

// records returns the normalized snapshots fetched after from, and the latest one of
// each kind fetched at or before it.
func (d *Deriver) records(ctx context.Context, accountID, vehicleID string, from time.Time) ([]core.Record, error) {
	snaps, err := d.st.SnapshotsSince(ctx, accountID, vehicleID, from, d.norm.Kinds())
	if err != nil {
		return nil, fmt.Errorf("snapshots: %w", err)
	}
	return d.normalize(vehicleID, snaps), nil
}

// normalize reads the stored responses into records.
func (d *Deriver) normalize(vehicleID string, snaps []Snapshot) []core.Record {
	records := make([]core.Record, 0, len(snaps))
	for _, s := range snaps {
		n, err := d.norm.Normalize(s.Kind, s.Payload)
		if err != nil {
			// Stored responses are valid JSON; an unreadable one is skipped, not fatal.
			d.log.Warn("unreadable snapshot", "vehicle", vehicleID, "source", s.Kind.Source, "endpoint", s.Kind.Endpoint,
				"fetched_at", s.FetchedAt, "err", err)
			continue
		}
		records = append(records, core.Record{
			Source: s.Kind.Source, FetchedAt: s.FetchedAt, CheckedAt: s.CheckedAt, Snapshot: n,
			MayFreeze: mayFreeze(d.norm, s.Kind.Source),
		})
	}
	return records
}

// normalizeHealth reads the stored responses into health records.
func (d *Deriver) normalizeHealth(vehicleID string, snaps []Snapshot) []core.HealthRecord {
	records := make([]core.HealthRecord, 0, len(snaps))
	for _, s := range snaps {
		h, err := d.norm.NormalizeHealth(s.Kind, s.Payload)
		if err != nil {
			d.log.Warn("unreadable snapshot", "vehicle", vehicleID, "source", s.Kind.Source, "endpoint", s.Kind.Endpoint,
				"fetched_at", s.FetchedAt, "err", err)
			continue
		}
		records = append(records, core.HealthRecord{Source: s.Kind.Source, FetchedAt: s.FetchedAt, CheckedAt: s.CheckedAt, Health: h})
	}
	return records
}
