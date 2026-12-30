package core

import (
	"slices"
	"sort"
	"time"
)

// Params tunes the detection. Each parameter isolates a choice that the vendor
// documentation does not settle.
type Params struct {
	// MinTripKm is the odometer increase, between two readings not seen driving, that
	// reveals a reconstructed trip.
	MinTripKm float64
	// MinChargeSoC is the SoC rise, in points, that reveals a reconstructed charge and
	// ends a trip's SoC reading. A smaller rise is taken as noise (rounding,
	// regenerative braking).
	MinChargeSoC float64
	// MaxSpanSoC is the highest SoC a reading of a charge may have to extend the span
	// kept for a battery capacity estimate. Assumption: above it, the power goes into
	// balancing the cells without raising the SoC, so the energy and the SoC change no
	// longer match. Applied where the readings are, at derivation: changing it takes a
	// rebuild to change the stored spans.
	MaxSpanSoC float64
	// SettleWindow is how long after a trip ends the readings that complete it (odometer,
	// arrival position, trip statistics) are still attached to it, and how long a charge
	// over waits for a position read after its end. The collector takes them right after
	// the transition.
	SettleWindow time.Duration
	// MaxChargePause is how long a charge ended by done or idle, the cable connected, may
	// resume: charging again within it goes on with the same charge. Assumption: a solar
	// charge stops at dusk and starts again in the morning, 16 hours later in a Belgian
	// December; after a longer pause, a day without sun, a new charge starts. 0: never.
	MaxChargePause time.Duration
	// MinUnpluggedCharge and MaxUnpluggedRise tell a battery electric vehicle's battery
	// estimating its level again from a charge: a rise of the SoC of at most
	// MaxUnpluggedRise points, between two readings that both say the cable is
	// disconnected and are less than MinUnpluggedCharge apart, is not a charge (seen on a
	// parked Polestar 2: 65 → 67 % in ten minutes). Assumptions: a charge plugged in and
	// unplugged between two such readings would have been read charging, the parked
	// interval being 10 minutes; a larger rise is a fast charge unseen rather than an
	// estimate. MinUnpluggedCharge 0: every rise is a charge.
	MinUnpluggedCharge time.Duration
	MaxUnpluggedRise   float64
	// MaxCableDelay is how long after a reading of the SoC without the cable a reading of
	// the cable is still the cable of that SoC: a source may read them apart, in the same
	// pass (the Polestar ID's telematics, then its gRPC's battery). Assumption: a pass
	// reads its endpoints within a minute. 0: only the cable read with the SoC.
	MaxCableDelay time.Duration
	// MaxSoCDip is how long a dip of the SoC while parked may last and be a wrong reading:
	// a rise back to at most the level read before the dip, that level read less than
	// MaxSoCDip before the rise, is no charge (seen on a parked Polestar 3, its cable
	// connected: 67, 65, 67 % ten minutes apart, the range unchanged). Assumption: a
	// battery loses no points to come back to them within half an hour without a charge
	// read. 0: every rise is a charge.
	MaxSoCDip time.Duration
	// ResumeBeforeArrival: the engine running again after a stop, before any new position
	// was read, continues the same trip (a short stop) instead of starting another.
	ResumeBeforeArrival bool
	// VehicleTimestamps narrows the bounds with the vehicle-side timestamps when they lie
	// within the polling bounds. Assumption: the vehicle stamps a value when it uploads
	// it, so the timestamp of a new value is an upper bound of the change.
	VehicleTimestamps bool
	// Capacity is the battery capacity that turns a change of SoC into energy.
	Capacity CapacitySource
	// MinParkedForRate is the parked time below which the loss while parked gives no rate
	// (ParkedStats' SoCLossPctPerDay and PowerW), in a period, a bucket or a band of
	// temperature. The SoC has a resolution of one point, and a car may lose a few just
	// after a drive: 5 points over 10 hours parked, on a day of several trips, made 12 % a
	// day. Assumption: from half a day parked, a point more or less moves the rate by 2
	// points a day at most. 0: any time.
	MinParkedForRate time.Duration
	// MinParkedStop is the parked interval below which its loss counts in the totals but
	// not in the rate nor the power. Just after a drive a car stays awake a while and its
	// SoC settles, and the SoC has a resolution of one point: a point lost in an hour after
	// a trip weighs as much as one lost over days asleep, for a sliver of the time, and the
	// rate would read well above the loss in standby. TeslaMate's vampire drain leaves out
	// the short stops for the same reason. 0: every interval.
	MinParkedStop time.Duration
	// ParkedClimateMargin is how far inside a parked interval of at least MinParkedStop a
	// reading must see the climate running (Climate.On or Preconditioning) for its loss to
	// leave the rate and the power: a night with the climate kept on loses far more than
	// the standby. Near the edges a car still runs it just after a drive, or preconditions
	// before the next one, which a stop of every day would otherwise lose. Assumption: a
	// preconditioning lasts under an hour.
	ParkedClimateMargin time.Duration
	// MinRefuelL is the rise of the tank's level, in litres, between two readings, that
	// reveals a refuel: its gauge alone moves by a litre or two (2.2 at most in two months of
	// two XC90s), and a refuel smaller than this is missed.
	MinRefuelL float64
	// MinRangePerL is how many km the range on the fuel must gain, per litre the level rose,
	// to tell at which stop the tank was filled. Assumption: 5, a car that burns 20 l per
	// 100 km; the range also moves with the driving, by less (seen: 320 km for 50 l at most).
	MinRangePerL float64
	// MaxRefuelMoveKm is how far the vehicle may have moved between the two readings of a
	// refuel and be said to have stood at one place: from the pump to a parking space.
	MaxRefuelMoveKm float64
	// SettleRefuel is how long after the level that reveals a refuel the trip meter as recent
	// as that level is waited for. Assumption: the collector reads both every hour, so that
	// two hours hold one of each.
	SettleRefuel time.Duration
	// MaxMeterGapKm is how far the distance of the vehicle's trip meter between two readings
	// may be from the odometer's, whose readings are whole kilometres at both ends.
	MaxMeterGapKm float64
	// MaxLevelAge is how long ago the tank's level may have last been read and be compared
	// to the next: past it, what happened between them is unknown, and a refuel among it is
	// missed. It bounds what a derivation replays when the vehicle no longer tells its level.
	MaxLevelAge time.Duration
	// MaxUploadSpan is how far apart the vehicle may date the values of one upload: its
	// position a moment before its trip meter. Assumption: under a minute (a tenth of a
	// second to three seconds seen).
	MaxUploadSpan time.Duration
}

// DefaultParams returns the parameters used without explicit configuration.
func DefaultParams() Params {
	return Params{
		MinTripKm:           1,
		MinChargeSoC:        2,
		MaxSpanSoC:          95,
		SettleWindow:        15 * time.Minute,
		MaxChargePause:      24 * time.Hour,
		MinUnpluggedCharge:  30 * time.Minute,
		MaxUnpluggedRise:    3,
		MaxCableDelay:       time.Minute,
		MaxSoCDip:           30 * time.Minute,
		ResumeBeforeArrival: true,
		VehicleTimestamps:   true,
		Capacity:            CapacityCatalogNet,
		MinParkedForRate:    12 * time.Hour,
		MinParkedStop:       6 * time.Hour,
		ParkedClimateMargin: time.Hour,
		MinRefuelL:          5,
		MinRangePerL:        5,
		MaxRefuelMoveKm:     1,
		SettleRefuel:        2 * time.Hour,
		MaxMeterGapKm:       1.5,
		MaxLevelAge:         14 * 24 * time.Hour,
		MaxUploadSpan:       time.Minute,
	}
}

// CapacitySource says which battery capacity an energy estimate rests on.
type CapacitySource string

// Capacity sources.
const (
	// CapacityCatalogNet is the net capacity of the vehicle's variant when the catalog
	// knows it, and else the API's. Assumption: the SoC runs from 0 to 100 % over the net
	// capacity; the vendor API reports the gross one (the published values), which would
	// overstate every energy by 4 to 8 %.
	CapacityCatalogNet CapacitySource = "catalog_net"
	// CapacityAPI is the capacity the vendor API reports with the vehicle's details.
	CapacityAPI CapacitySource = "api"
)

// Capacity is the battery capacity an energy estimate rests on.
type Capacity struct {
	KWh    float64
	Source CapacitySource // CapacityCatalogNet or CapacityAPI, where it came from
}

// NetCapacity returns the net capacity, in kWh, of the vehicle whose details a snapshot
// holds, when it is known. It may depend on the snapshot's readings and on what never
// changes for the vehicle (its VIN), nothing else: an incremental derivation and a
// rebuild must give the same energies.
type NetCapacity func(Snapshot) (float64, bool)

// Cursor is where an incremental derivation resumes. After Settled, no trip or charge was in
// progress; replaying the records from From (the state is rebuilt, nothing is detected
// up to Settled) gives the same result as a derivation of the whole history.
type Cursor struct {
	Settled time.Time
	From    time.Time
}

// Result is the outcome of a derivation: the events detected after the cursor it
// started from, and the cursor to resume from.
//
// A trip that has ended but may still be completed by upcoming readings is included:
// the next derivation, which starts before it, replaces it; so is a charge that has
// ended but may still get its position. Trips and charges still in progress are not:
// the charge in progress is InProgress, apart.
type Result struct {
	Trips   []Trip
	Charges []Charge
	Refuels []Refuel
	// InProgress is the charge still open at the latest reading, as it stands: not an
	// event, never saved, and gone from the next derivation once the charge ends, when
	// Charges holds it under the same DetectedAt.
	InProgress Value[ChargeInProgress]
	// Versions are the versions of the vehicle's software first read after the cursor.
	Versions []SoftwareVersion
	Cursor   Cursor
}

// Derive detects trips and charges in records, sorted or not.
//
// records must hold every record fetched after from.From, and the latest record of each
// kind fetched at or before it. Only events detected after from.Settled are
// returned; a zero cursor derives the whole history. net gives the vehicle's net
// capacity for CapacityCatalogNet; nil when it is unknown.
func Derive(records []Record, from Cursor, p Params, net NetCapacity) Result {
	d := &detector{p: p, net: net, res: Result{Cursor: from}}
	ps := points(records)
	for i, pt := range ps {
		prev := d.st
		d.levels.observe(pt, &d.st)
		d.st.apply(pt)
		live := pt.at.After(from.Settled)
		if live {
			d.settleCharge(pt)
			d.stepTrip(pt, prev)
			d.expireResumable(pt)
			d.stepCharge(pt, prev, ps[i+1:])
			d.stepSoftware(pt)
		}
		d.track(pt)
		lastOfTime := i == len(ps)-1 || !ps[i+1].at.Equal(pt.at)
		if live && lastOfTime {
			d.placeCharge()
		}
		// Never settle on the last readings: a reading stored later may bear their time.
		groupEnd := lastOfTime && i < len(ps)-1
		// Nor while a cable read later may undo a charge.
		if live && groupEnd && d.trip == nil && d.awaitingArrival.IsZero() && d.charge == nil && d.ended == nil && d.resumable == nil &&
			d.fuel.awaited.IsZero() &&
			(d.awaitingCable.IsZero() || pt.at.After(d.awaitingCable.Add(d.p.MaxCableDelay))) &&
			!d.levels.dipping(d.st.snap.SoC, pt.at, d.p.MaxSoCDip) {
			d.res.Cursor = Cursor{Settled: pt.at, From: d.cursorFrom()}
		}
	}
	if d.trip != nil && d.trip.phase == tripEnding {
		if t := d.buildTrip(d.trip, &d.st); !t.stayed() {
			d.res.Trips = append(d.res.Trips, t)
		}
	}
	d.releaseCharge()
	if d.charge != nil && d.charge.c.Reconstructed {
		d.res.Charges = append(d.res.Charges, d.buildCharge(d.charge))
	} else if d.charge != nil {
		d.res.InProgress = Value[ChargeInProgress]{V: d.inProgress(ps), OK: true}
	}
	for i := range d.res.Trips {
		t := &d.res.Trips[i]
		t.Sources = sourcesIn(ps, earlier(t.Start.Before, t.DetectedAt), later(t.End.Before, t.DetectedAt))
		if v := outsideTemp(ps, t.DetectedAt, t.End.Before); v.OK && !t.Reconstructed {
			t.OutsideTempC = v
		}
	}
	for i := range d.res.Charges {
		c := &d.res.Charges[i]
		c.Sources = sourcesIn(ps, earlier(c.Start.Before, c.DetectedAt), later(c.End.Before, c.DetectedAt))
		if !c.Reconstructed {
			c.MaxCurrentA, c.Phases = chargeCurrent(ps, c.Start.Before, c.End.Before)
			c.OutsideTempC = outsideTemp(ps, c.DetectedAt, c.End.Before)
		}
	}
	d.res.Refuels = refuels(ps, from.Settled, p)
	return d.res
}

// expireResumable lets the resumable charge go once it may no longer resume: the cable
// read disconnected, a trip (driven away, the cable disconnected unseen), or
// MaxChargePause over. Checked at every reading, so that the cursor settles even when
// no energy reading comes.
func (d *detector) expireResumable(p point) {
	r, s := d.resumable, d.st.snap
	if r != nil && (d.trip != nil || s.Connection.OK && s.Connection.V == Disconnected ||
		!p.at.Before(r.endLimit.Add(d.p.MaxChargePause))) {
		d.resumable = nil
	}
}

// sourcesIn returns the sources of the readings within [from, to], sorted: those of an
// event from its start (its first reading seen running or charging, or the one that
// revealed it) to its end. Never before: those readings come after the cursor's
// settled time, which an incremental derivation replays as a rebuild does. The window
// always holds the reading that revealed the event, at DetectedAt: the vehicle's
// timestamps may narrow a reconstructed event's bounds to before it, and an event that
// went on moves them after it, either way to an instant at which no reading may have
// been fetched. An event always has a source: the store refuses one without.
func sourcesIn(ps []point, from, to time.Time) []string {
	var out []string
	for i := sort.Search(len(ps), func(i int) bool { return !ps[i].at.Before(from) }); i < len(ps) && !ps[i].at.After(to); i++ {
		if src := ps[i].source; src != "" && !slices.Contains(out, src) {
			out = append(out, src)
		}
	}
	slices.Sort(out)
	return out
}

// outsideTemp returns the mean of the outside temperatures of the responses fetched within
// [from, to]: a trip's or a charge's from the reading that detected it, after the cursor's settled time
// as every reading an incremental derivation replays, to its end. Each response counts
// once, at its fetch: its confirmation moves as a run of identical responses grows, which
// would make an incremental derivation and a rebuild differ. A response covering the
// climate without a temperature counts for nothing. Absent when none was fetched: the trip
// keeps the one fetched last before it (detector.outside), the charge none.
func outsideTemp(ps []point, from, to time.Time) Value[float64] {
	var sum float64
	n := 0
	for i := sort.Search(len(ps), func(i int) bool { return !ps[i].at.Before(from) }); i < len(ps) && !ps[i].at.After(to); i++ {
		p := ps[i]
		if p.confirm || p.snap.Covers&FieldClimate == 0 || !p.snap.OutsideTempC.OK {
			continue
		}
		sum += p.snap.OutsideTempC.V
		n++
	}
	if n == 0 {
		return Value[float64]{}
	}
	return Value[float64]{V: sum / float64(n), OK: true}
}

// chargeCurrent returns the highest current of the responses fetched within [from, to],
// and the phases of the latest one with a current: a charge's, from its first reading
// seen charging, after the cursor's settled time as every reading an incremental
// derivation replays, to its end. A current of zero (a Tesla on DC, whose AC side draws
// nothing; a charge paused) tells neither. Assumption: the phases of a charge are those
// of its last reading, the vehicle drawing on as many from its start.
func chargeCurrent(ps []point, from, to time.Time) (current Value[float64], phases Value[int]) {
	for i := sort.Search(len(ps), func(i int) bool { return !ps[i].at.Before(from) }); i < len(ps) && !ps[i].at.After(to); i++ {
		s := ps[i].snap
		if ps[i].confirm || s.Covers&FieldChargeDetails == 0 || !s.CurrentA.OK || s.CurrentA.V <= 0 {
			continue
		}
		// Undated, as a maximum is: one fact of the charge.
		if !current.OK || s.CurrentA.V > current.V {
			current = Value[float64]{V: s.CurrentA.V, OK: true}
		}
		phases = Value[int]{V: s.Phases.V, OK: s.Phases.OK}
	}
	return current, phases
}

// point is a reading: a record at its FetchedAt, or again, unchanged, at its CheckedAt.
type point struct {
	at      time.Time
	row     time.Time // FetchedAt of the record
	confirm bool
	source  string
	snap    Snapshot
	freeze  bool // Record.MayFreeze
}

func points(records []Record) []point {
	ps := make([]point, 0, 2*len(records))
	for _, r := range records {
		if r.Snapshot.Covers == 0 {
			continue
		}
		f, c := r.FetchedAt.UTC(), r.CheckedAt.UTC()
		ps = append(ps, point{at: f, row: f, source: r.Source, snap: r.Snapshot, freeze: r.MayFreeze})
		if c.After(f) {
			ps = append(ps, point{at: c, row: f, confirm: true, source: r.Source, snap: r.Snapshot, freeze: r.MayFreeze})
		}
	}
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if !a.at.Equal(b.at) {
			return a.at.Before(b.at)
		}
		if ia, ib := a.snap.Covers.index(), b.snap.Covers.index(); ia != ib {
			return ia < ib
		}
		return a.row.Before(b.row)
	})
	return ps
}

// state is the latest known value of every field.
type state struct {
	snap Snapshot
	seen [fieldCount]time.Time // last reading of each field
	row  [fieldCount]time.Time // FetchedAt of the record holding each field
	// freeze: the record holding each field is of a source that may freeze.
	freeze [fieldCount]bool
}

func (s *state) apply(p point) {
	s.snap.merge(p.snap)
	for c := p.snap.Covers; c != 0; c &= c - 1 {
		i := c.index()
		s.seen[i], s.row[i], s.freeze[i] = p.at, p.row, p.freeze
	}
}

func (s *state) seenAt(f Field) time.Time { return s.seen[f.index()] }
func (s *state) mayFreeze(f Field) bool   { return s.freeze[f.index()] }
func (s *state) rowAt(f Field) time.Time  { return s.row[f.index()] }

// energyRun follows the SoC down to the end of a trip: it keeps the lowest reading
// until the vehicle charges or the SoC clearly rises.
type energyRun struct {
	soc, rng Value[float64]
	frozen   bool
	// fell: the vehicle was read charging first, at a lower SoC than the run's lowest,
	// which a charge never makes it: it drove on unseen before charging, and the run's
	// lowest is not where the drive ended.
	fell bool
}

func (r *energyRun) reset(s Snapshot) {
	r.soc, r.rng, r.frozen, r.fell = s.SoC, s.RangeKm, false, false
}

func (r *energyRun) observe(s Snapshot, minRise float64) {
	if !s.SoC.OK {
		return
	}
	charging := s.Charging.OK && s.Charging.V == ChargingActive
	// Frozen by a charge or a rise, the run's lowest is the level before it: read charging
	// below it, the vehicle drove unseen in between all the same.
	if r.frozen {
		r.fell = r.fell || charging && r.soc.OK && s.SoC.V < r.soc.V
		return
	}
	switch {
	case charging:
		r.frozen, r.fell = true, r.soc.OK && s.SoC.V < r.soc.V
	case !r.soc.OK || s.SoC.V <= r.soc.V:
		r.soc, r.rng = s.SoC, s.RangeKm
	case s.SoC.V >= r.soc.V+minRise:
		r.frozen = true
	}
}

// socReading is a state of charge and its paired range, dated by the vehicle's clock
// (SoC.At), with the earliest FetchedAt of the records supplying them: kept while it
// can still be picked as a trip's start level, so that a trip whose start is dated
// before a SoC already fetched can take the last level the vehicle measured before it
// started.
type socReading struct {
	soc, rng Value[float64]
	row      time.Time
}

func socReadingOf(st *state) socReading {
	s := st.snap
	rng := s.RangeKm
	if rng.OK && !rng.At.IsZero() && rng.At.After(s.SoC.At) {
		rng = Value[float64]{}
	}
	row := st.rowAt(FieldSoC)
	if rng.OK {
		row = earliestSet(row, st.rowAt(FieldRange))
	}
	return socReading{soc: s.SoC, rng: rng, row: row}
}

// detector runs the trip and charge state machines over the readings, in time order.
//
// The trackers (st, lastNotRunning, unread, lastNotCharging, odoMark, idleRun,
// socHistory) depend only on the readings, never on the machines: this is what lets a
// derivation resume from a cursor by replaying the recent records.
type detector struct {
	p   Params
	net NetCapacity
	st  state
	res Result

	awaitingArrival time.Time // odometer stamp of the last reconstructed trip still missing its position

	lastNotRunning  time.Time // last reading of a stopped engine or an asleep vehicle (any make that reports Asleep; see unread)
	lastNotCharging time.Time // last reading of a charging status other than charging
	// charged is when the vehicle was last read charging, as it dated that reading when
	// its timestamps are trusted, and chargedRow that reading's record: a drive an
	// odometer read again hides may have been before or after it.
	charged, chargedRow time.Time
	parked              parkedReadings
	odoMark             state        // state at the last odometer reading
	idleRun             energyRun    // SoC since the last odometer reading
	socHistory          []socReading // vehicle-timestamped SoC readings still eligible as a trip's start, sorted by SoC.At
	// unread is the last reading of the vehicle awake or out of reach. Later than the last
	// odometer reading, the vehicle may have driven unseen since that reading (a Tesla in
	// its sleep window): an asleep reading then does not bound a trip's start, whose
	// odometer is that reading's. Without any odometer reading, it does.
	unread time.Time

	// outside is the outside temperature of the latest response fetched that tells one: a
	// trip's when none is fetched while it runs (a temperature that holds).
	outside Value[float64]

	fuel fuelTracker

	// software is the latest version of the software read, and seen when it was last
	// read: the version a new one follows.
	software     Value[string]
	softwareSeen time.Time
	// notInstalling is the last reading of the software without an installation in
	// progress, and installing bounds the start of the one in progress: zero when none is,
	// or when its start is not bounded (no reading before it).
	notInstalling time.Time
	installing    Bounds
	installTarget string
	completed     bool

	trip   *tripBuilder
	charge *chargeBuilder
	ended  *endedCharge
	// resumable is the latest charge, ended with the cable connected, while it may resume.
	resumable *chargeBuilder
	// awaitingCable is the latest rise of the SoC decided without its cable, none read
	// after it yet: one read within MaxCableDelay may still undo the charge.
	awaitingCable time.Time
	// levels are the latest two levels of the SoC: a rise back to the first may end a dip.
	levels socLevels
}

// socLevel is a level of the SoC and when it was last read.
type socLevel struct {
	soc  Value[float64]
	seen time.Time
}

// socLevels are the level of the SoC before the latest change (last) and the one before
// it (first): with the SoC read now, 67, 65 and 67 % for a dip.
type socLevels struct{ first, last socLevel }

// observe notes the level p leaves, when p reads another SoC than st holds.
func (l *socLevels) observe(p point, st *state) {
	n, o := p.snap.SoC, st.snap.SoC
	if p.snap.Covers&FieldSoC == 0 || !n.OK || !o.OK || n.V == o.V {
		return
	}
	l.first, l.last = l.last, socLevel{soc: o, seen: st.seenAt(FieldSoC)}
}

// recovered tells whether soc, read at at, only returns to the level read before a dip
// that began less than maxDip before.
func (l *socLevels) recovered(soc float64, at time.Time, maxDip time.Duration) bool {
	f := l.first
	return maxDip > 0 && f.soc.OK && l.last.soc.OK && l.last.soc.V < f.soc.V &&
		soc <= f.soc.V && at.Sub(f.seen) < maxDip
}

// dipping tells whether the SoC read is below the level read less than maxDip before:
// a rise back to it may still come and undo a charge, so the cursor waits, so that the
// derivation that reads the rise also reads the level before the dip.
func (l *socLevels) dipping(soc Value[float64], at time.Time, maxDip time.Duration) bool {
	f := l.last
	return maxDip > 0 && soc.OK && f.soc.OK && soc.V < f.soc.V && at.Sub(f.seen) < maxDip
}

// stepSoftware reports a version of the software read for the first time: one that
// differs from the latest version read, which a reading without one leaves as it is.
func (d *detector) stepSoftware(p point) {
	v := d.st.snap.Software
	if p.snap.Covers&FieldSoftware == 0 || !v.OK || d.software.OK && d.software.V == v.V {
		return
	}
	var after time.Time
	if d.software.OK {
		after = d.softwareSeen
	}
	start := d.installing
	if d.installTarget != "" && d.installTarget != v.V {
		start = Bounds{}
	}
	d.res.Versions = append(d.res.Versions, SoftwareVersion{
		DetectedAt: p.at, Version: v.V, Installed: Bounds{After: after, Before: p.at}, InstallStarted: start,
	})
}

func (d *detector) clearInstallation() {
	d.installing, d.installTarget, d.completed = Bounds{}, "", false
}

// trackSoftware keeps update evidence separate from version confirmations. A
// successful completion can precede the installed version by several polls.
func (d *detector) trackSoftware(p *point) {
	s := &p.snap
	if s.Covers&FieldSoftware != 0 && s.Software.OK {
		changed := d.software.OK && d.software.V != s.Software.V
		d.software, d.softwareSeen = s.Software, p.at
		if changed || !d.installing.Before.IsZero() && d.installTarget == s.Software.V {
			d.clearInstallation()
			d.notInstalling = p.at
			return
		}
	}
	if s.Covers&FieldSoftwareUpdate == 0 {
		return
	}
	u := s.SoftwareUpdate
	if u.OK && u.V.Status == UpdateInstalling {
		if d.completed || d.installTarget != "" && u.V.Version != "" && d.installTarget != u.V.Version {
			d.clearInstallation()
		}
		if d.installing.Before.IsZero() && !d.notInstalling.IsZero() {
			d.installing = Bounds{After: d.notInstalling, Before: p.at}
		}
		if u.V.Version != "" {
			d.installTarget = u.V.Version
		}
		return
	}
	d.notInstalling = p.at
	if done := s.SoftwareCompleted; done.OK && !d.installing.Before.IsZero() && (done.V == "" || d.installTarget == "" || done.V == d.installTarget) {
		if done.V != "" {
			d.installTarget = done.V
		}
		d.completed = true
		return
	}
	// An empty queue after explicit completion is consistent with success.
	// A different pending update or a conflicting completion supersedes it.
	if !d.completed || u.OK || s.SoftwareCompleted.OK {
		d.clearInstallation()
	}
}

func (d *detector) track(p point) {
	s, c := d.st.snap, p.snap.Covers
	d.trackSoftware(&p)
	// A response without a temperature (a car just woken) keeps the one before, as the
	// trip's mean leaves it out.
	if c&FieldClimate != 0 && !p.confirm && p.snap.OutsideTempC.OK {
		// Undated, as a mean is: one fact of the trip, whichever response it comes from.
		d.outside = Value[float64]{V: p.snap.OutsideTempC.V, OK: true}
	}
	sleep, odo := c&FieldSleep != 0 && s.Sleep.OK, d.st.seenAt(FieldOdometer)
	if sleep && s.Sleep.V != Asleep {
		d.unread = p.at
	}
	if (c&FieldEngine != 0 && s.Engine.OK && s.Engine.V != EngineRunning) ||
		(sleep && s.Sleep.V == Asleep && (odo.IsZero() || !d.unread.After(odo))) {
		d.lastNotRunning = p.at
	}
	if c&FieldCharging != 0 && s.Charging.OK && s.Charging.V != ChargingActive {
		d.lastNotCharging = p.at
	}
	if c&FieldCharging != 0 && !p.confirm && s.Charging.OK && s.Charging.V == ChargingActive {
		at := p.at
		if d.p.VehicleTimestamps && !s.Charging.At.IsZero() && s.Charging.At.Before(at) {
			at = s.Charging.At
		}
		if !at.Before(d.charged) {
			d.charged, d.chargedRow = at, p.row
		}
	}
	if c&FieldOdometer != 0 {
		d.odoMark = d.st
		d.idleRun.reset(s)
	} else if c&FieldPosition != 0 && d.p.VehicleTimestamps && s.Position.OK && !s.Position.At.IsZero() &&
		!s.Position.At.After(d.odoMark.seenAt(FieldOdometer)) && !s.Position.At.Before(d.odoMark.snap.Position.At) {
		// Recorded by the vehicle before the odometer reading, though read after it: the
		// position it had then, where a trip the next odometer reading reveals started.
		i := FieldPosition.index()
		d.odoMark.snap.Position, d.odoMark.seen[i], d.odoMark.row[i] = s.Position, p.at, p.row
	}
	if c&FieldSoC != 0 {
		if !p.confirm && d.p.VehicleTimestamps && s.SoC.OK && !s.SoC.At.IsZero() {
			d.recordSoC(socReadingOf(&d.st))
		}
		d.idleRun.observe(s, d.p.MinChargeSoC)
		if d.trip != nil {
			d.trip.run.observe(s, d.p.MinChargeSoC)
		}
	}
	d.trackParked(p)
	d.pruneSoCHistory()
	d.fuel.observe(p, &d.st, d.p)
}

// recordSoC inserts r into socHistory sorted by SoC.At, updating an existing entry at
// the same timestamp unless r repeats the same SoC without a range while the existing
// entry has one. Updating an identical reading advances its supplying row to the newer
// record so Cursor.From does not lag behind.
func (d *detector) recordSoC(r socReading) {
	i := sort.Search(len(d.socHistory), func(i int) bool {
		return !d.socHistory[i].soc.At.Before(r.soc.At)
	})
	if i < len(d.socHistory) && d.socHistory[i].soc.At.Equal(r.soc.At) {
		e := &d.socHistory[i]
		if r.soc.V == e.soc.V && !r.rng.OK && e.rng.OK {
			return
		}
		*e = r
		return
	}
	d.socHistory = slices.Insert(d.socHistory, i, r)
}

// pruneSoCHistory drops readings that no future startEnergy call can pick:
//   - a reconstructed trip can only query at the current odometer's vehicle timestamp
//     (old in unseenSince), so only the last reading at or before it is needed;
//   - an observed trip can only query at or after obsFloor = later(lastNotRunning,
//     seenAt(FieldOdometer)), so only readings after obsFloor plus the last one at or
//     before obsFloor are needed.
//
// Nothing is dropped before the first odometer reading, whose vehicle timestamp is not
// known yet (and Cursor.From is still zero then).
func (d *detector) pruneSoCHistory() {
	if !d.st.snap.OdometerKm.OK || len(d.socHistory) <= 1 {
		return
	}
	odoAt := d.st.snap.OdometerKm.At
	obsFloor := later(d.lastNotRunning, d.st.seenAt(FieldOdometer))
	keepOdo, keepObs := -1, -1
	for i, r := range d.socHistory {
		if !odoAt.IsZero() && !r.soc.At.After(odoAt) {
			keepOdo = i
		}
		if !r.soc.At.After(obsFloor) {
			keepObs = i
		}
	}
	kept := d.socHistory[:0]
	for i, r := range d.socHistory {
		if i == keepOdo || i == keepObs || r.soc.At.After(obsFloor) {
			kept = append(kept, r)
		}
	}
	d.socHistory = kept
}

// cursorFrom returns the earliest record FetchedAt an incremental derivation must replay
// from: the latest odometer reading, the rows supplying the kept socHistory entries, and
// the last charge read after that odometer's vehicle timestamp.
// Zero before any odometer reading.
func (d *detector) cursorFrom() time.Time {
	from := d.st.rowAt(FieldOdometer)
	if from.IsZero() {
		return time.Time{}
	}
	for _, r := range d.socHistory {
		from = earliestSet(from, r.row)
	}
	// A charge read after the odometer the vehicle recorded bears on the drive the next
	// one reveals (reconstructTrip): replayed as long as it may.
	if d.charged.After(d.st.snap.OdometerKm.At) {
		from = earliestSet(from, d.chargedRow)
	}
	// Replay the baseline and installation even after trips and charges settle.
	// An unavailable update service must not block their delivery.
	from = earliestSet(from, d.installing.After)
	// The next refuel rests on the trip meters read around the level it rises from.
	from = earliestSet(from, d.fuel.from)
	// Rebuild the paired uploads even when the cursor settled mid-stop.
	return earliestSet(from, d.parked.previous.row, d.parked.latest.row, d.parked.plugRow)
}

// narrow returns the earliest of limit and the vehicle timestamps that lie in
// [floor, limit].
func (d *detector) narrow(limit, floor time.Time, hints ...time.Time) time.Time {
	if !d.p.VehicleTimestamps {
		return limit
	}
	for _, h := range hints {
		if !h.IsZero() && !h.Before(floor) && h.Before(limit) {
			limit = h
		}
	}
	return limit
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// earliestSet returns the earliest non-zero time in ts, or zero if all are zero.
func earliestSet(ts ...time.Time) time.Time {
	var best time.Time
	for _, t := range ts {
		if !t.IsZero() && (best.IsZero() || t.Before(best)) {
			best = t
		}
	}
	return best
}

func diff(a, b Value[float64]) Value[float64] {
	if !a.OK || !b.OK {
		return Value[float64]{}
	}
	return Value[float64]{V: a.V - b.V, OK: true}
}

// capacity is the battery capacity of the latest readings. The machines take it at the
// reading that ends an event, never when they build it: an event is built at the first
// reading after its settle window, which may be a confirmation that an incremental
// derivation saw earlier than a rebuild (a run of identical responses grows), and a
// change of the details in between would give them different energies.
func (d *detector) capacity() Value[Capacity] { return CapacityOf(d.st.snap, d.p, d.net) }

// CapacityOf is the battery capacity an energy estimate of the vehicle whose readings
// s holds rests on, as p.Capacity says: the net one when net knows it, else the API's;
// unknown without either. net may be nil.
func CapacityOf(s Snapshot, p Params, net NetCapacity) Value[Capacity] {
	if p.Capacity == CapacityCatalogNet && net != nil {
		if kwh, ok := net(s); ok {
			return Value[Capacity]{V: Capacity{KWh: kwh, Source: CapacityCatalogNet}, OK: true}
		}
	}
	if !s.CapacityKWh.OK {
		return Value[Capacity]{}
	}
	return Value[Capacity]{V: Capacity{KWh: s.CapacityKWh.V, Source: CapacityAPI}, OK: true}
}

// energy estimates the energy of a SoC change, in kWh.
func energy(from, to Value[float64], c Value[Capacity]) Value[float64] {
	d := diff(from, to)
	if !d.OK || !c.OK {
		return Value[float64]{}
	}
	return Value[float64]{V: d.V / 100 * c.V.KWh, OK: true}
}
