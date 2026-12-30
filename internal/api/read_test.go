package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
)

var update = flag.Bool("update", false, "rewrite the golden files of testdata/")

// golden compares a JSON body, indented, with testdata/name: the files are the
// contract of the API. go test ./internal/api -update rewrites them.
func golden(t *testing.T, name, body string) {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(body), "", "  "); err != nil {
		t.Fatalf("%s: invalid JSON %q: %v", name, body, err)
	}
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("%s differs from the contract:\n%s\nwant:\n%s", name, buf.String(), want)
	}
}

// memReader is an in-memory Reader, States and ChargeCosts, filtering and paging like
// the store. The currency and places are those of its memSettings.
type memReader struct {
	power            *ChargerPower
	measurement      core.ChargingMeasurement
	measurementPaths []MeasurementSource

	pictures map[string][]byte
	vehicles map[string][]Vehicle // by account
	trips    map[string][]core.Trip
	charges  map[string][]core.Charge
	tracks   map[string][][2]float64 // of the imported trips, by source:id
	current  map[string][]core.Record
	sleep    map[string][]core.Record // the responses telling whether it sleeps
	climate  map[string][]core.Record // the responses telling whether the climate runs
	health   map[string][]core.HealthRecord
	versions map[string][]core.SoftwareVersion
	open     map[string]core.ChargeInProgress // the charges in progress, by vehicle
	net      core.NetCapacity                 // the one of the last InProgress
	entered  []EnteredCost
	marks    map[string]core.Value[core.TripMark] // by vehicle and trip ID (tripKey)
	markErr  error                                // returned by the methods of TripMarks when set
	settings *memSettings
	next     int // of the entered costs' IDs
	writes   int // calls of the methods that write the entered costs
	err      error
	costErr  error     // returned by the methods of ChargeCosts when set
	modelErr error     // returned by SetVehicleModel when set
	at       time.Time // last Current time
}

func newMemReader(settings *memSettings) *memReader {
	return &memReader{
		vehicles: map[string][]Vehicle{}, trips: map[string][]core.Trip{},
		charges: map[string][]core.Charge{}, current: map[string][]core.Record{}, sleep: map[string][]core.Record{},
		climate: map[string][]core.Record{},
		marks:   map[string]core.Value[core.TripMark]{}, settings: settings,
	}
}

// tripKey names a vehicle's trip in memReader.marks.
func tripKey(vehicle string, ref EventRef) string {
	if ref.Source != "" {
		return vehicle + "/" + ref.Source + ":" + ref.SourceID
	}
	return vehicle + "/" + ref.DetectedAt.UTC().Format(time.RFC3339Nano)
}

func tripRef(t core.Trip) EventRef {
	if t.Import.OK {
		return EventRef{Source: t.Import.V.Source, SourceID: t.Import.V.SourceID}
	}
	return EventRef{DetectedAt: t.DetectedAt}
}

func (m *memReader) TripMarks(_ context.Context, _, vehicle string, trips []core.Trip) ([]core.Value[core.TripMark], error) {
	out := make([]core.Value[core.TripMark], len(trips))
	for i, t := range trips {
		out[i] = m.marks[tripKey(vehicle, tripRef(t))]
	}
	return out, m.markErr
}

func (m *memReader) SetTripMarks(_ context.Context, acc, vehicle string, refs []EventRef, mark core.Value[core.TripMark]) error {
	if m.markErr != nil {
		return m.markErr
	}
	for _, ref := range refs {
		if m.accountOf(vehicle) != acc || !slices.ContainsFunc(m.trips[vehicle], func(t core.Trip) bool {
			return tripKey(vehicle, tripRef(t)) == tripKey(vehicle, ref)
		}) {
			return ErrNotFound
		}
	}
	for _, ref := range refs {
		if mark.OK {
			m.marks[tripKey(vehicle, ref)] = mark
		} else {
			delete(m.marks, tripKey(vehicle, ref))
		}
	}
	return nil
}

// SetChargePlace sets the PlaceMark of the stored charge, as the store reads it with the
// charge.
func (m *memReader) SetChargePlace(ctx context.Context, acc, vehicle string, ref EventRef, mark core.Value[core.PlaceMark]) error {
	i := slices.IndexFunc(m.charges[vehicle], func(c core.Charge) bool { return isEvent(ref, c.DetectedAt, c.Import) })
	if m.accountOf(vehicle) != acc || i < 0 {
		return ErrNotFound
	}
	if mark.OK && mark.V.PlaceID.OK {
		if _, ok, _ := m.settings.Place(ctx, acc, mark.V.PlaceID.V); !ok {
			return ErrNotFound
		}
	}
	m.charges[vehicle][i].PlaceMark = mark
	return nil
}

func costID(n int) string { return fmt.Sprintf("c0570000-0000-4000-8000-%012d", n) }

// accountOf is the account of a vehicle.
func (m *memReader) accountOf(vehicle string) string {
	for acc, vs := range m.vehicles {
		if slices.ContainsFunc(vs, func(v Vehicle) bool { return v.ID == vehicle }) {
			return acc
		}
	}
	return ""
}

func (m *memReader) enteredOf(vehicle string) []core.EnteredCost {
	var out []core.EnteredCost
	for _, e := range m.entered {
		if e.VehicleID == vehicle {
			out = append(out, e.EnteredCost)
		}
	}
	return out
}

// priced gives charges with every other charge of the vehicle as deciding: attached
// over the whole history, as the store does with fewer.
func (m *memReader) priced(ctx context.Context, acc, vehicle string, charges []core.Charge) PricedCharges {
	var deciding []core.Charge
	for _, c := range m.charges[vehicle] {
		if !slices.ContainsFunc(charges, func(d core.Charge) bool { return d.DetectedAt.Equal(c.DetectedAt) }) {
			deciding = append(deciding, c)
		}
	}
	cur, _ := m.settings.Currency(ctx, acc)
	places, _ := m.settings.Places(ctx, acc)
	return PricedCharges{Charges: charges, Deciding: deciding, Entered: m.enteredOf(vehicle), Currency: cur, Places: places}
}

// attachedTo is the index in m.entered of the cost the charge takes, or -1.
func (m *memReader) attachedTo(vehicle string, c core.Charge) int {
	charges := m.charges[vehicle]
	i := slices.IndexFunc(charges, func(d core.Charge) bool { return d.DetectedAt.Equal(c.DetectedAt) })
	attached, _ := core.AttachCosts(charges, m.enteredOf(vehicle))
	if i < 0 || !attached[i].OK {
		return -1
	}
	return slices.IndexFunc(m.entered, func(e EnteredCost) bool {
		return e.VehicleID == vehicle && e.ChargeDetectedAt.Equal(attached[i].V.ChargeDetectedAt)
	})
}

// chargeAt is the derived charge detected at at.
func (m *memReader) chargeAt(vehicle string, at time.Time) (core.Charge, bool) {
	i := slices.IndexFunc(m.charges[vehicle], func(c core.Charge) bool { return !c.Import.OK && c.DetectedAt.Equal(at) })
	if i < 0 {
		return core.Charge{}, false
	}
	return m.charges[vehicle][i], true
}

func (m *memReader) SetChargeCost(_ context.Context, acc, vehicle string, e core.EnteredCost) error {
	m.writes++
	c, ok := m.chargeAt(vehicle, e.ChargeDetectedAt)
	switch {
	case m.costErr != nil:
		return m.costErr
	case !ok || m.accountOf(vehicle) != acc:
		return ErrNotFound
	}
	e.WindowAfter, e.WindowBefore = c.Start.After, c.End.Before
	if i := m.attachedTo(vehicle, c); i >= 0 {
		if e.ImportFingerprint == "" {
			e.ImportFingerprint = m.entered[i].ImportFingerprint
		}
		m.entered[i].EnteredCost = e
		return nil
	}
	m.next++
	m.entered = append(m.entered, EnteredCost{ID: costID(m.next), VehicleID: vehicle, EnteredAt: t0, EnteredCost: e})
	return nil
}

func (m *memReader) DeleteChargeCost(_ context.Context, acc, vehicle string, at time.Time) error {
	m.writes++
	if m.costErr != nil {
		return m.costErr
	}
	c, ok := m.chargeAt(vehicle, at)
	if !ok || m.accountOf(vehicle) != acc {
		return ErrNotFound
	}
	i := m.attachedTo(vehicle, c)
	if i < 0 {
		return ErrNotFound
	}
	m.entered = slices.Delete(m.entered, i, i+1)
	return nil
}

func (m *memReader) orphans(acc string) []EnteredCost {
	var out []EnteredCost
	for _, v := range m.vehicles[acc] {
		_, orphans := core.AttachCosts(m.charges[v.ID], m.enteredOf(v.ID))
		for _, e := range m.entered {
			if e.VehicleID == v.ID && slices.Contains(orphans, e.EnteredCost) {
				out = append(out, e)
			}
		}
	}
	slices.SortFunc(out, func(a, b EnteredCost) int { return b.WindowAfter.Compare(a.WindowAfter) })
	return out
}

func (m *memReader) OrphanCosts(_ context.Context, acc string) ([]EnteredCost, error) {
	return m.orphans(acc), m.costErr
}

// costOf is the index in m.entered of the account's cost id, or -1.
func (m *memReader) costOf(acc, id string) int {
	return slices.IndexFunc(m.entered, func(e EnteredCost) bool { return e.ID == id && m.accountOf(e.VehicleID) == acc })
}

func (m *memReader) AttachEnteredCost(_ context.Context, acc, id, vehicle string, at time.Time) error {
	m.writes++
	if m.costErr != nil {
		return m.costErr
	}
	k := m.costOf(acc, id)
	c, ok := m.chargeAt(vehicle, at)
	if k < 0 || !ok || m.accountOf(vehicle) != acc {
		return ErrNotFound
	}
	if i := m.attachedTo(vehicle, c); i >= 0 && m.entered[i].ID != id {
		return ErrChargeHasCost
	}
	e := &m.entered[k]
	e.VehicleID, e.ChargeDetectedAt, e.WindowAfter, e.WindowBefore = vehicle, c.DetectedAt, c.Start.After, c.End.Before
	return nil
}

func (m *memReader) DeleteEnteredCost(_ context.Context, acc, id string) error {
	m.writes++
	if m.costErr != nil {
		return m.costErr
	}
	k := m.costOf(acc, id)
	if k < 0 {
		return ErrNotFound
	}
	m.entered = slices.Delete(m.entered, k, k+1)
	return nil
}

func (m *memReader) ReceiptMatchData(_ context.Context, acc string, from, to time.Time) (ReceiptMatchData, error) {
	if m.costErr != nil {
		return ReceiptMatchData{}, m.costErr
	}
	out := ReceiptMatchData{Fingerprints: map[string]bool{}}
	if m.settings != nil {
		if c, ok := m.settings.currency[acc]; ok {
			out.Currency = core.Value[core.Currency]{V: c, OK: true}
		}
		out.Places = slices.Clone(m.settings.places[acc])
	}
	for _, e := range m.entered {
		if m.accountOf(e.VehicleID) == acc && e.ImportFingerprint != "" {
			out.Fingerprints[e.ImportFingerprint] = true
		}
	}
	if from.IsZero() || to.IsZero() {
		return out, nil
	}
	for _, v := range m.vehicles[acc] {
		var derived []core.Charge
		for _, c := range m.charges[v.ID] {
			if c.Import.OK {
				continue
			}
			derived = append(derived, c)
		}
		attached, _ := core.AttachCosts(derived, m.enteredOf(v.ID))
		for i, c := range derived {
			if c.Start.After.After(to) || c.End.Before.Before(from) {
				continue
			}
			out.Candidates = append(out.Candidates, ReceiptChargeCandidate{
				VehicleID: v.ID,
				Charge:    c,
				Entered:   attached[i],
			})
		}
	}
	return out, nil
}

func (m *memReader) ApplyReceiptCosts(_ context.Context, acc string, items []ReceiptApplyItem) (ReceiptApplyResult, error) {
	m.writes++
	if m.costErr != nil {
		return ReceiptApplyResult{}, m.costErr
	}
	// Apply each item sequentially on a private working copy so attachments (including
	// orphans that re-attach once a sibling charge receives a cost) and fingerprint
	// uniqueness match PostgreSQL's in-transaction execution, committing only if all pass.
	work := slices.Clone(m.entered)
	nextID := m.next
	var res ReceiptApplyResult

	attachedIn := func(vehicle string, c core.Charge) int {
		var costs []core.EnteredCost
		for _, e := range work {
			if e.VehicleID == vehicle {
				costs = append(costs, e.EnteredCost)
			}
		}
		attached, _ := core.AttachCosts(m.charges[vehicle], costs)
		k := slices.IndexFunc(m.charges[vehicle], func(x core.Charge) bool { return !x.Import.OK && x.DetectedAt.Equal(c.DetectedAt) })
		if k < 0 || !attached[k].OK {
			return -1
		}
		return slices.IndexFunc(work, func(e EnteredCost) bool {
			return e.VehicleID == vehicle && e.ChargeDetectedAt.Equal(attached[k].V.ChargeDetectedAt)
		})
	}

	for _, it := range items {
		c, ok := m.chargeAt(it.VehicleID, it.Cost.ChargeDetectedAt)
		if !ok || m.accountOf(it.VehicleID) != acc {
			return ReceiptApplyResult{}, ErrNotFound
		}
		att := attachedIn(it.VehicleID, c)
		if att >= 0 && !it.Replace {
			return ReceiptApplyResult{}, ErrChargeHasCost
		}
		if fp := it.Cost.ImportFingerprint; fp != "" {
			dup := slices.IndexFunc(work, func(e EnteredCost) bool {
				return m.accountOf(e.VehicleID) == acc && e.ImportFingerprint == fp
			})
			if dup >= 0 && dup != att {
				return ReceiptApplyResult{}, ErrDuplicateReceipt
			}
		}
		e := it.Cost
		e.WindowAfter, e.WindowBefore = c.Start.After, c.End.Before
		if att >= 0 {
			work[att].EnteredCost = e
			res.Replaced++
		} else {
			nextID++
			work = append(work, EnteredCost{
				ID: costID(nextID), VehicleID: it.VehicleID, EnteredAt: t0, EnteredCost: e,
			})
		}
		res.Applied++
	}
	m.entered, m.next = work, nextID
	return res, nil
}

func (m *memReader) Vehicles(_ context.Context, acc string) ([]Vehicle, error) {
	return m.vehicles[acc], m.err
}

func (m *memReader) Vehicle(_ context.Context, acc, id string) (Vehicle, bool, error) {
	for _, v := range m.vehicles[acc] {
		if v.ID == id {
			return v, true, m.err
		}
	}
	return Vehicle{}, false, m.err
}

func pageEvents[E any](events []E, q EventQuery, bounds func(E) (core.Bounds, core.Bounds, EventKey)) []E {
	var out []E
	for _, e := range events {
		start, end, key := bounds(e)
		switch {
		case !q.From.IsZero() && !end.Before.After(q.From) && start.Before.Before(q.From):
		case !q.To.IsZero() && !start.After.Before(q.To):
		case q.After != nil && compareKeys(key, *q.After) >= 0:
		default:
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b E) int {
		_, _, ka := bounds(a)
		_, _, kb := bounds(b)
		return compareKeys(kb, ka)
	})
	if q.Limit == 0 {
		return out
	}
	return out[:min(len(out), q.Limit)]
}

// compareKeys orders events as the store does: by date (start.before), detection, then import.
func compareKeys(a, b EventKey) int {
	if c := a.Dated.Compare(b.Dated); c != 0 {
		return c
	}
	if c := a.DetectedAt.Compare(b.DetectedAt); c != 0 {
		return c
	}
	return strings.Compare(a.Import, b.Import)
}

func tripBounds(t core.Trip) (core.Bounds, core.Bounds, EventKey) {
	return t.Start, t.End, eventKey(t.Start, t.DetectedAt, t.Import)
}

func chargeBounds(c core.Charge) (core.Bounds, core.Bounds, EventKey) {
	return c.Start, c.End, eventKey(c.Start, c.DetectedAt, c.Import)
}

// isEvent tells whether an event is the one ref names.
func isEvent(ref EventRef, detected time.Time, imp core.Value[core.Import]) bool {
	if ref.Source != "" {
		return imp.OK && imp.V.Source == ref.Source && imp.V.SourceID == ref.SourceID
	}
	return !imp.OK && detected.Equal(ref.DetectedAt)
}

func (m *memReader) ListSoftwareVersions(_ context.Context, _, vehicle string, q EventQuery) ([]core.SoftwareVersion, error) {
	return pageEvents(m.versions[vehicle], q, func(v core.SoftwareVersion) (core.Bounds, core.Bounds, EventKey) {
		return v.Installed, v.Installed, EventKey{DetectedAt: v.DetectedAt}
	}), m.err
}

func (m *memReader) ListTrips(_ context.Context, _, vehicle string, q EventQuery) ([]core.Trip, error) {
	return pageEvents(m.trips[vehicle], q, tripBounds), m.err
}

func (m *memReader) FindTrip(_ context.Context, _, vehicle string, ref EventRef) (core.Trip, bool, error) {
	for _, t := range m.trips[vehicle] {
		if isEvent(ref, t.DetectedAt, t.Import) {
			return t, true, m.err
		}
	}
	return core.Trip{}, false, m.err
}

func (m *memReader) TripTrack(_ context.Context, _, vehicle string, ref EventRef) (Track, bool, error) {
	key := ref.Source + ":" + ref.SourceID
	if ref.Source == "" { // a derived trip's, the tracks completing it
		key = ref.DetectedAt.UTC().Format(idFormat)
	}
	for _, t := range m.trips[vehicle] {
		if line, ok := m.tracks[key]; ok && isEvent(ref, t.DetectedAt, t.Import) {
			return Track{Dated: t.Dated(), EndedAt: t.End.Before, Line: line}, true, m.err
		}
	}
	return Track{}, false, m.err
}

func (m *memReader) ListCharges(ctx context.Context, acc, vehicle string, q EventQuery) (PricedCharges, error) {
	places, _ := m.settings.Places(ctx, acc)
	kept := slices.DeleteFunc(slices.Clone(m.charges[vehicle]), func(c core.Charge) bool { return !q.Place.Keeps(c, places) })
	return m.priced(ctx, acc, vehicle, pageEvents(kept, q, chargeBounds)), m.err
}

func (m *memReader) FindCharge(ctx context.Context, acc, vehicle string, ref EventRef) (PricedCharges, bool, error) {
	i := slices.IndexFunc(m.charges[vehicle], func(c core.Charge) bool { return isEvent(ref, c.DetectedAt, c.Import) })
	if i < 0 {
		return PricedCharges{}, false, m.err
	}
	return m.priced(ctx, acc, vehicle, []core.Charge{m.charges[vehicle][i]}), true, m.err
}

func (m *memReader) Imports(_ context.Context, _, vehicle string) ([]Import, error) {
	byName := map[string]*Import{}
	add := func(start core.Bounds, imp core.Value[core.Import], trip bool) {
		if !imp.OK {
			return
		}
		i := byName[imp.V.Source]
		if i == nil {
			i = &Import{Source: imp.V.Source, StartedFrom: start.After, StartedTo: start.After}
			byName[imp.V.Source] = i
		}
		if trip {
			i.Trips++
		} else {
			i.Charges++
		}
		if start.After.Before(i.StartedFrom) {
			i.StartedFrom = start.After
		}
		if start.After.After(i.StartedTo) {
			i.StartedTo = start.After
		}
		if imp.V.ImportedAt.After(i.LastImportedAt) {
			i.LastImportedAt = imp.V.ImportedAt
		}
	}
	for _, t := range m.trips[vehicle] {
		add(t.Start, t.Import, true)
	}
	for _, c := range m.charges[vehicle] {
		add(c.Start, c.Import, false)
	}
	var out []Import
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		out = append(out, *byName[name])
	}
	return out, m.err
}

func (m *memReader) DeleteImport(_ context.Context, _, vehicle, source string) (bool, error) {
	from := func(imp core.Value[core.Import]) bool { return imp.OK && imp.V.Source == source }
	n := len(m.trips[vehicle]) + len(m.charges[vehicle])
	m.trips[vehicle] = slices.DeleteFunc(m.trips[vehicle], func(t core.Trip) bool { return from(t.Import) })
	m.charges[vehicle] = slices.DeleteFunc(m.charges[vehicle], func(c core.Charge) bool { return from(c.Import) })
	return len(m.trips[vehicle])+len(m.charges[vehicle]) < n, m.err
}

func (m *memReader) ChargeHistory(ctx context.Context, acc string) ([]PricedCharges, error) {
	var out []PricedCharges
	for _, v := range m.vehicles[acc] {
		out = append(out, m.priced(ctx, acc, v.ID, m.charges[v.ID]))
	}
	return out, m.err
}

func (m *memReader) BatteryHistory(ctx context.Context, acc, vehicle string, to time.Time) ([]core.TripRange, PricedCharges, error) {
	p, err := m.PeriodEvents(ctx, acc, vehicle, time.Time{}, to)
	return core.TripRanges(p.Trips), p.PricedCharges, err
}

// PeriodEvents keeps, like the store, the events dated in [from, to) (core.Dated), with
// the sequence around them: those that started (Start.After) from the earliest of them,
// or from, up to to, and the latest one of each kind before: Summarize keeps the latest
// of both.
func (m *memReader) PeriodEvents(ctx context.Context, acc, vehicle string, from, to time.Time) (Period, error) {
	var orphans []core.EnteredCost
	for _, o := range m.orphans(acc) {
		if o.VehicleID == vehicle {
			orphans = append(orphans, o.EnteredCost)
		}
	}
	start := from
	earliest := func(b core.Bounds) {
		if d := core.Dated(b); !d.Before(from) && d.Before(to) && b.After.Before(start) {
			start = b.After
		}
	}
	for _, t := range m.trips[vehicle] {
		earliest(t.Start)
	}
	for _, c := range m.charges[vehicle] {
		earliest(c.Start)
	}
	return Period{
		Trips:         inPeriod(m.trips[vehicle], start, to, tripBounds),
		PricedCharges: m.priced(ctx, acc, vehicle, inPeriod(m.charges[vehicle], start, to, chargeBounds)),
		Orphans:       orphans,
	}, m.err
}

// inPeriod keeps the events that started (Start.After) in [from, to), and the latest one
// that started before from.
func inPeriod[E any](events []E, from, to time.Time, bounds func(E) (core.Bounds, core.Bounds, EventKey)) []E {
	var out []E
	var prior []E
	var priorStart time.Time
	var priorKey EventKey
	for _, e := range events {
		start, _, key := bounds(e)
		later := prior == nil || cmp.Or(start.After.Compare(priorStart), key.DetectedAt.Compare(priorKey.DetectedAt),
			strings.Compare(key.Import, priorKey.Import)) > 0
		switch {
		case !start.After.Before(to):
		case !start.After.Before(from):
			out = append(out, e)
		case later:
			prior, priorStart, priorKey = []E{e}, start.After, key
		}
	}
	return append(out, prior...)
}

func (m *memReader) Current(_ context.Context, _, vehicle string, at time.Time) (core.Current, error) {
	m.at = at
	return core.Latest(m.current[vehicle]), m.err
}

// Fixtures: a commute day of the vehicle car, whose connection is active; parked, a
// vehicle whose grant is lost; foreign, the vehicle of another account.
const (
	car     = "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a01"
	parked  = "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a02"
	foreign = "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a03"
	// chosen is an EX30 its details do not tell apart from the Twin Motor: its driver
	// chose the Single Motor Extended Range, with the standard charger.
	chosen = "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a04"
	// unserved is a vehicle whose market the vendor's API does not serve.
	unserved = "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a05"
	// shared is a Polestar of the Data Portal, which tells no family: its driver chose
	// its variant. Its owner then stopped sharing it with the credential.
	shared = "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a06"
)

func h(hh, mm int) time.Time {
	return t0.Truncate(24 * time.Hour).Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

func some[T any](v T) core.Value[T] { return core.Value[T]{V: v, OK: true} }

var (
	home = core.Position{Lat: 45.764, Lon: 4.8357}
	work = core.Position{Lat: 45.7797, Lon: 4.927}
)

// fromVolvo are the sources of the derived fixtures.
var fromVolvo = []string{"volvo"}

// fromAPI is the capacity of the fixtures' energies: 80 kWh, as the vendor reports.
var fromAPI = some(core.Capacity{KWh: 80, Source: core.CapacityAPI})

func fixtures(m *memReader) {
	m.vehicles[account] = []Vehicle{
		{ID: car, VIN: "YV1SMLT0000DT0001", AuthorizedAt: h(5, 0), RefreshedAt: h(6, 0), Collection: &Collection{
			PassedAt: h(7, 0), Mode: "charging", ReadAt: h(6, 59), NextAt: h(7, 1),
			Quota:   map[string]time.Time{"location": h(9, 0), "energy": h(8, 0)},
			Failure: CollectionFailure{At: h(6, 40), Endpoint: "location", Status: 403, Kind: "quota"},
		}},
		{
			ID: parked, VIN: "YV1SMLT0000DT0002", AuthorizedAt: h(5, 0), ReauthReason: "refresh token expired", ReauthAt: h(6, 30),
			Collection: &Collection{
				PassedAt: h(7, 0), Mode: "parked", ReadAt: h(6, 20), PausedUntil: h(7, 10), Quota: map[string]time.Time{},
				Failure: CollectionFailure{At: h(6, 30), Kind: "token"},
			},
		},
		{ID: chosen, VIN: "YV1SMLT0000DT0004", AuthorizedAt: h(5, 0), VariantID: "ex30-er-2024", ACMaxKW: some(11.0)},
		{
			ID: unserved, VIN: "YV1SMLT0000DT0005", AuthorizedAt: h(5, 0), MarketRefusedAt: h(5, 1),
			Collection: &Collection{
				PassedAt: h(5, 1), Mode: "parked", Quota: map[string]time.Time{},
				Failure: CollectionFailure{At: h(5, 1), Endpoint: "energy-state", Status: 404, Kind: "market"},
			},
		},
		{
			ID: shared, VIN: polestarVIN, Provider: "polestar", VariantID: "ps2-lr-dual-2021", UnsharedAt: h(6, 0),
			Collection: &Collection{
				PassedAt: h(7, 0), Mode: "parked", ReadAt: h(5, 50), Quota: map[string]time.Time{},
				Failure: CollectionFailure{At: h(6, 0), Endpoint: "battery", Status: 403, Kind: "unshared"},
			},
		},
	}
	m.vehicles["other"] = []Vehicle{{ID: foreign, VIN: "YV1SMLT0000DT0003"}}
	m.trips[car] = []core.Trip{
		{
			DetectedAt: h(7, 1), Start: core.Bounds{After: h(6, 55), Before: h(7, 1)}, End: core.Bounds{After: h(7, 39), Before: h(7, 40)},
			Sources:         fromVolvo,
			StartOdometerKm: some(12400.0), EndOdometerKm: some(12432.0), DistanceKm: some(32.0),
			StartSoC: some(62.0), EndSoC: some(54.5), StartRangeKm: some(248.0), EndRangeKm: some(218.0), EnergyKWh: some(6.0),
			Capacity: fromAPI,
			From:     some(home), To: some(work), TripMeterKm: some(32.2), ConsumptionKWhPer100km: some(18.1),
			OutsideTempC: some(8.5),
		},
		{
			// Revealed by the odometer after an outage: no position, no vehicle figures.
			DetectedAt: h(13, 0), Reconstructed: true, Sources: fromVolvo,
			Start: core.Bounds{After: h(12, 0), Before: h(13, 0)}, End: core.Bounds{After: h(12, 0), Before: h(13, 0)},
			StartOdometerKm: some(12432.0), EndOdometerKm: some(12440.0), DistanceKm: some(8.0),
		},
		{
			DetectedAt: h(16, 41), Start: core.Bounds{After: h(16, 35), Before: h(16, 41)}, End: core.Bounds{After: h(17, 24), Before: h(17, 25)},
			Sources: fromVolvo,
			// No SoC was read: the capacity is known, the energy is not.
			StartOdometerKm: some(12440.0), EndOdometerKm: some(12473.0), DistanceKm: some(33.0),
			From: some(work), To: some(home),
			Capacity: some(core.Capacity{KWh: 75, Source: core.CapacityCatalogNet}),
		},
	}
	m.charges[car] = []core.Charge{
		{
			DetectedAt: h(18, 30), Start: core.Bounds{After: h(18, 20), Before: h(18, 30)}, End: core.Bounds{After: h(21, 55), Before: h(21, 56)},
			Sources: fromVolvo,
			Type:    some(core.AC), StartSoC: some(47.0), EndSoC: some(80.0), TargetSoC: some(80.0),
			EnergySoCKWh: some(26.4), EnergyPowerKWh: some(25.3), Position: some(home),
			Capacity: fromAPI, MaxCurrentA: some(16.0), Phases: some(3), OutsideTempC: some(6.5),
		},
		{
			DetectedAt: h(4, 0), Reconstructed: true, Sources: fromVolvo,
			Start: core.Bounds{After: h(1, 0), Before: h(4, 0)}, End: core.Bounds{After: h(1, 0), Before: h(4, 0)},
			StartSoC: some(40.0), EndSoC: some(62.0), EnergySoCKWh: some(17.6),
			Capacity: fromAPI,
		},
	}
	nrg := core.Snapshot{
		Covers: core.FieldSoC | core.FieldRange | core.FieldCharging | core.FieldConnection | core.FieldChargeType | core.FieldPower | core.FieldTargetSoC,
		SoC:    core.Some(64.0, h(19, 2)), RangeKm: core.Some(256.0, h(19, 2)),
		Charging: core.Some(core.ChargingActive, h(19, 2)), Connection: core.Some(core.Connected, h(19, 2)),
		ChargeType: core.Some(core.AC, h(19, 2)), PowerW: core.Some(7400.0, h(19, 2)), TargetSoC: core.Some(80.0, h(19, 2)),
	}
	sleeps := func(f, c time.Time, st core.SleepState) core.Record {
		return core.Record{FetchedAt: f, CheckedAt: c, Snapshot: core.Snapshot{Covers: core.FieldSleep, Sleep: core.Some(st, time.Time{})}}
	}
	m.sleep[car] = []core.Record{
		sleeps(h(7, 45), h(11, 30), core.Asleep),
		sleeps(h(13, 30), h(16, 30), core.Asleep),
		sleeps(h(17, 30), h(18, 15), core.Awake),
	}
	m.current[car] = []core.Record{
		{FetchedAt: h(17, 26), CheckedAt: h(19, 0), Snapshot: core.Snapshot{Covers: core.FieldEngine, Engine: core.Some(core.EngineStopped, h(17, 25))}},
		{FetchedAt: h(19, 3), CheckedAt: h(19, 3), Snapshot: nrg},
		{FetchedAt: h(17, 30), CheckedAt: h(19, 0), Snapshot: core.Snapshot{Covers: core.FieldOdometer, OdometerKm: core.Some(12473.0, h(17, 25))}},
		{FetchedAt: h(17, 30), CheckedAt: h(18, 30), Snapshot: core.Snapshot{Covers: core.FieldPosition, Position: core.Some(home, h(17, 25))}},
		// Details come without a vehicle timestamp: an XC40 of 2021, whose capacity
		// recognizes its variant.
		{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: withSheet(details("XC40", 2021, 78.012, true), xc40Sheet)},
	}
	// Its picture on a host the relay does not serve: none given.
	ex30 := withSheet(details("EX30", 2024, 69.0, true), core.Sheet{Colour: "Moss Yellow", Picture: "https://example.com/ex30.png"})
	m.current[chosen] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: ex30}}
	m.current[shared] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: polestarDetails(2024)}}
}

// details is the snapshot of a details response; a vehicle not electric is a plug-in
// hybrid.
func details(family string, year int, kwh float64, electric bool) core.Snapshot {
	pt := core.PlugInHybrid
	if electric {
		pt = core.Electric
	}
	return core.Snapshot{
		Covers: core.FieldCapacity | core.FieldModel, CapacityKWh: some(kwh),
		Family: some(family), ModelYear: some(year), Powertrain: some(pt),
	}
}

// xc40Sheet is what a Volvo's details tell of it, as an XC40 of 2024 in production.
var xc40Sheet = core.Sheet{
	Colour: "Jupiter", Gearbox: core.Automatic, Drive: core.RearWheelDrive, Steering: core.LeftHand, PowerKW: 185,
	GrossWeightKg: 2520, Seats: 5, FirstRegistration: "2021-03-15", Picture: xc40Picture,
}

const xc40Picture = "https://cas.volvocars.com/image/dynamic/MY21_2017/x.png?market=se&w=1920"

// withSheet adds a sheet to details.
func withSheet(s core.Snapshot, sh core.Sheet) core.Snapshot {
	s.Covers |= core.FieldSheet
	s.Sheet = some(sh)
	return s
}

// polestarDetails is what the Data Portal tells of a Polestar's model, from its VIN: the
// brand and the model year, no family nor capacity.
func polestarDetails(year int) core.Snapshot {
	return core.Snapshot{
		Covers: core.FieldModel, Brand: some("polestar"), ModelYear: some(year), Powertrain: some(core.Electric),
	}
}

var eur, _ = core.CurrencyOf("EUR")

// homePlace holds the evening charge, whose window spans a change of price: peak hours
// until 22:00 in Paris, off-peak after. With its charger's power, the cost of the
// charge is an interval, 5.24 to 5.79 € (ADR example). The night charge, reconstructed,
// has no position and is at no place: its cost is unknown.
func homePlace(t *testing.T) core.Place {
	t.Helper()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return core.Place{
		ID: placeID(1), Name: homeName, Position: home, RadiusM: 100, Location: paris, MaxPowerKW: some(11.0),
		Tariff: []core.TariffVersion{{
			ValidFrom: core.Date{Year: 2026, Month: time.August, Day: 1}, PricePerKWh: 0.2142,
			Windows: []core.PriceWindow{{From: 22 * 60, To: 6 * 60, PricePerKWh: 0.1589}},
		}},
	}
}

func readerEnv(t *testing.T) (*env, *http.Cookie) {
	t.Helper()
	e := newEnv(t, 10)
	fixtures(e.reader)
	e.settings.currency[account] = eur
	e.settings.places[account] = []core.Place{homePlace(t)}
	e.settings.next = 1
	return e, e.session(t, "admin")
}

func TestVehiclesJSON(t *testing.T) {
	e, c := readerEnv(t)
	resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles", c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "vehicles.json", body)
	_, body = get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+parked, c)
	golden(t, "vehicle-reauth-required.json", body)

	for _, id := range []string{foreign, "0B5C6C3E-3F0E-4A57-9D3B-2F4F9E8D1A09", "not-a-uuid", "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a0'"} {
		for _, suffix := range []string{"", "/state", "/trips", "/charges", "/refuels", "/refuels/2026-09-28T07:01:00Z", "/trips/2026-09-28T07:01:00Z", "/stats", "/battery"} {
			resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+id+suffix, c)
			if resp.status != http.StatusNotFound {
				t.Errorf("%s%s: %d", id, suffix, resp.status)
			}
			wantError(t, body, "not_found")
		}
	}
	// No vehicle yet: an empty list, not null.
	_, body = get(t, noFollow(), e.api.URL+"/api/v1/vehicles", e.session(t, "other"))
	if body != `{"items":[{"id":"`+foreign+`","vin":"YV1SMLT0000DT0003","alias":null,"capacity_when_new_kwh":null,"idle_before_sleep_minutes":null,`+
		`"model":{"family":null,"model_year":null,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":null},"sheet":null,"connection":{"provider":"volvo","status":"active","api_key":"instance","credential":null,"authorized_at":null,"refreshed_at":null,"reauth_at":null,"reauth_reason":null},`+
		`"market_refused_at":null,"unshared_at":null,"collection":null}]}`+"\n" {
		t.Errorf("other account: %s", body)
	}
	e.reader.vehicles["other"] = nil
	if _, body = get(t, noFollow(), e.api.URL+"/api/v1/vehicles", e.session(t, "other")); body != `{"items":[]}`+"\n" {
		t.Errorf("no vehicle: %s", body)
	}
}

func TestVehicleModel(t *testing.T) {
	vin := "YV12ZEL9XRS000001" // motor code EL: the Single Motor of the EX30
	tests := []struct {
		name    string
		vin     string
		details core.Snapshot
		want    string
	}{
		{
			"recognized", vin, details("EX30", 2024, 69.0, true),
			`{"family":"EX30","model_year":2024,"variant":{"id":"ex30-er-2024","name":"EX30 Single Motor Extended Range",` +
				`"gross_kwh":69,"net_kwh":64,"ac_max_kw":11,"ac_option_kw":22,"dc_max_kw":153},"variant_source":"detected","ac_max_kw":null,"powertrain":"electric"}`,
		},
		{
			"several candidates", "YV1SMLT0000DT0001", details("EX30", 2024, 69.0, true),
			`{"family":"EX30","model_year":2024,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":"electric"}`,
		},
		{
			"unknown family", vin, details("EX-SIM", 2026, 80, true),
			`{"family":"EX-SIM","model_year":2026,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":"electric"}`,
		},
		{
			// It would be recognized, were it battery electric.
			"hybrid", vin, details("EX30", 2024, 69.0, false),
			`{"family":"EX30","model_year":2024,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":"plugin_hybrid"}`,
		},
		{
			"a plug-in hybrid recognized: no DC", "", details("V60", 2027, 18.819, false),
			`{"family":"V60","model_year":2027,"variant":{"id":"v60-phev-2022","name":"V60 T6 / T8 Plug-in Hybrid (18.8 kWh)",` +
				`"gross_kwh":18.8,"net_kwh":14.9,"ac_max_kw":6.4,"ac_option_kw":null,"dc_max_kw":null},"variant_source":"detected","ac_max_kw":null,"powertrain":"plugin_hybrid"}`,
		},
		{
			"fuel type unknown", vin,
			core.Snapshot{Covers: core.FieldCapacity | core.FieldModel, CapacityKWh: some(69.0), Family: some("EX30")},
			`{"family":"EX30","model_year":null,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":null}`,
		},
		{
			"year and capacity unknown", "",
			core.Snapshot{Covers: core.FieldModel, Family: some("EX90"), Powertrain: some(core.Electric)},
			`{"family":"EX90","model_year":null,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":"electric"}`,
		},
		{"details never read", vin, core.Snapshot{}, `{"family":null,"model_year":null,"variant":null,"variant_source":null,"ac_max_kw":null,"powertrain":null}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, c := readerEnv(t)
			e.reader.vehicles[account][0].VIN = tt.vin
			e.reader.current[car] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: tt.details}}
			resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car, c)
			if resp.status != http.StatusOK {
				t.Fatalf("status %d: %s", resp.status, body)
			}
			var v struct {
				Model json.RawMessage `json:"model"`
			}
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			if string(v.Model) != tt.want {
				t.Errorf("model = %s\nwant    %s", v.Model, tt.want)
			}
		})
	}
}

func TestStateJSON(t *testing.T) {
	e, c := readerEnv(t)
	e.clk.Advance(14 * time.Hour)
	resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/state", c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "state.json", body)
	if !e.reader.at.Equal(e.clk.Now()) {
		t.Errorf("state read as of %s", e.reader.at)
	}
	// Never read: every value is null, the connection is still known.
	_, body = get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+parked+"/state", c)
	golden(t, "state-unknown.json", body)
}

// TestStateSleep: a vehicle that tells whether it sleeps (Tesla), asleep since its
// first reading so.
func TestStateSleep(t *testing.T) {
	e, c := readerEnv(t)
	asleep := core.Snapshot{Covers: core.FieldSleep, Sleep: core.Some(core.Asleep, time.Time{})}
	e.reader.current[car] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 30), Snapshot: asleep}}
	_, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/state", c)
	var st struct {
		Sleep json.RawMessage `json:"sleep"`
	}
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	want := `{"value":"asleep","reported_at":null,"fetched_at":"2026-09-28T05:00:00Z","checked_at":"2026-09-28T05:30:00Z"}`
	if string(st.Sleep) != want {
		t.Errorf("sleep = %s\nwant    %s", st.Sleep, want)
	}
}

func TestTripsJSON(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car + "/trips"

	resp, body := get(t, noFollow(), base+"?limit=2", c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "trips-page-1.json", body)
	var p struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(body), &p); err != nil || p.NextCursor == nil {
		t.Fatalf("page 1: %v", err)
	}
	_, body = get(t, noFollow(), base+"?limit=2&cursor="+*p.NextCursor, c)
	golden(t, "trips-page-2.json", body)

	_, body = get(t, noFollow(), base+"/2026-09-28T07:01:00Z", c)
	golden(t, "trip.json", body)
	// The ID, to the microsecond, finds the trip too.
	if _, again := get(t, noFollow(), base+"/"+p.Items[0].ID, c); again == body || !strings.Contains(again, `"id":"2026-09-28T16:41:00.000000Z"`) {
		t.Errorf("by ID: %s", again)
	}
	for _, id := range []string{"2026-09-28T07:02:00Z", "yesterday"} {
		resp, body := get(t, noFollow(), base+"/"+id, c)
		if resp.status != http.StatusNotFound {
			t.Errorf("%s: %d", id, resp.status)
		}
		wantError(t, body, "not_found")
	}

	t.Run("period: the events that may overlap it", func(t *testing.T) {
		for _, tt := range []struct {
			query string
			ids   []string
		}{
			{"", []string{"16:41", "13:00", "07:01"}},
			{"?from=2026-09-28T12:30:00Z&to=2026-09-28T16:00:00Z", []string{"13:00"}},
			{"?from=2026-09-28T07:40:00Z", []string{"16:41", "13:00"}},                 // ended before 07:40: out
			{"?from=2026-09-28T07:39:30%2B00:00", []string{"16:41", "13:00", "07:01"}}, // may still be driving
			{"?to=2026-09-28T06:55:00Z", nil},                                          // started after 06:55: out
			{"?to=2026-09-28T06:56:00Z", []string{"07:01"}},
		} {
			_, body := get(t, noFollow(), base+tt.query, c)
			var p struct {
				Items []struct {
					DetectedAt time.Time `json:"detected_at"`
				} `json:"items"`
			}
			if err := json.Unmarshal([]byte(body), &p); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, it := range p.Items {
				ids = append(ids, it.DetectedAt.Format("15:04"))
			}
			if !slices.Equal(ids, tt.ids) {
				t.Errorf("%q: %v, want %v", tt.query, ids, tt.ids)
			}
		}
	})
	t.Run("invalid parameters", func(t *testing.T) {
		for query, param := range map[string]string{
			"?limit=0": "limit", "?limit=201": "limit", "?limit=ten": "limit",
			"?from=yesterday": "from", "?to=2026-09-28": "to",
			"?from=2026-09-28T12:00:00Z&to=2026-09-28T12:00:00Z": "from must be before to",
			"?cursor=!!":               "cursor",
			"?cursor=bm90LWEtY3Vyc29y": "cursor", // "not-a-cursor"
			"?cursor=MTIuYWI":          "cursor", // "12.ab"
		} {
			resp, body := get(t, noFollow(), base+query, c)
			if resp.status != http.StatusBadRequest || !strings.Contains(body, param) {
				t.Errorf("%s: %d %s", query, resp.status, body)
			}
			wantError(t, body, "invalid_parameter")
		}
	})
}

// TestChargesAtPlace reads the list, its totals and its CSV file of each group of the
// charges by place.
func TestChargesAtPlace(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car
	home := homePlace(t).ID
	for _, tt := range []struct {
		place, kind string
		want        []string // the IDs, newest first
	}{
		{"", "", []string{"2026-09-28T18:30:00.000000Z", "2026-09-28T04:00:00.000000Z"}},
		{home, "", []string{"2026-09-28T18:30:00.000000Z"}},
		{strings.ToUpper(home), "", []string{"2026-09-28T18:30:00.000000Z"}},
		{"outside", "", nil},
		{"elsewhere", "", []string{"2026-09-28T04:00:00.000000Z"}},
		{"elsewhere", "AC", []string{"2026-09-28T04:00:00.000000Z"}},
		{"elsewhere", "DC", nil},
		{"", "DC", nil},
		{"no_position", "", []string{"2026-09-28T04:00:00.000000Z"}},
		{"00000000-0000-4000-8000-000000000000", "", nil}, // a place the account lacks
	} {
		t.Run("place="+tt.place+"/type="+tt.kind, func(t *testing.T) {
			query := "?from=2026-09-27T00:00:00Z&to=2026-09-30T00:00:00Z&place=" + url.QueryEscape(tt.place)
			if tt.kind != "" {
				query += "&type=" + tt.kind
			}
			var ids []string
			for cursor := ""; ; {
				resp, body := get(t, noFollow(), base+"/charges"+query+"&limit=1"+cursor, c)
				if resp.status != http.StatusOK {
					t.Fatalf("status %d: %s", resp.status, body)
				}
				var p struct {
					Items []struct {
						ID string `json:"id"`
					} `json:"items"`
					NextCursor *string `json:"next_cursor"`
				}
				if err := json.Unmarshal([]byte(body), &p); err != nil {
					t.Fatal(err)
				}
				for _, i := range p.Items {
					ids = append(ids, i.ID)
				}
				if p.NextCursor == nil {
					break
				}
				cursor = "&cursor=" + url.QueryEscape(*p.NextCursor)
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("listed %v, want %v", ids, tt.want)
			}
			_, body := get(t, noFollow(), base+"/stats"+query, c)
			var stats struct {
				Totals struct {
					Charges struct {
						Count int `json:"count"`
					} `json:"charges"`
					Trips struct {
						Count int `json:"count"`
					} `json:"trips"`
				} `json:"totals"`
			}
			if err := json.Unmarshal([]byte(body), &stats); err != nil {
				t.Fatal(err)
			}
			if stats.Totals.Charges.Count != len(tt.want) || stats.Totals.Trips.Count == 0 {
				t.Errorf("stats count %d charges, %d trips; want %d charges and every trip: %s",
					stats.Totals.Charges.Count, stats.Totals.Trips.Count, len(tt.want), body)
			}
			_, body = get(t, noFollow(), base+"/charges.csv"+query, c)
			if rows := strings.Count(body, "\r\n") - 1; rows != len(tt.want) {
				t.Errorf("CSV of %d rows, want %d:\n%s", rows, len(tt.want), body)
			}
		})
	}
	for _, path := range []string{"/charges", "/stats", "/charges.csv"} {
		resp, body := get(t, noFollow(), base+path+"?type=fast", c)
		if resp.status != http.StatusBadRequest || !strings.Contains(body, "type") {
			t.Errorf("%s: %d %s", path, resp.status, body)
		}
		for _, place := range []string{"home", "Outside", "5e1f0000"} {
			resp, body := get(t, noFollow(), base+path+"?place="+place, c)
			if resp.status != http.StatusBadRequest || !strings.Contains(body, "place") {
				t.Errorf("%s?place=%s: %d %s", path, place, resp.status, body)
			}
			wantError(t, body, "invalid_parameter")
		}
	}
}

func TestChargesJSON(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car + "/charges"
	resp, body := get(t, noFollow(), base, c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "charges.json", body)
	_, body = get(t, noFollow(), base+"/2026-09-28T18:30:00.000000Z", c)
	golden(t, "charge.json", body)
	for _, id := range []string{"2026-09-28T18:31:00Z", "yesterday"} {
		if resp, body := get(t, noFollow(), base+"/"+id, c); resp.status != http.StatusNotFound {
			t.Errorf("charge %s: %d %s", id, resp.status, body)
		}
	}
	if resp, body := get(t, noFollow(), base+"?limit=0", c); resp.status != http.StatusBadRequest {
		t.Errorf("invalid limit: %d %s", resp.status, body)
	}
	// Another vehicle's events are not listed.
	if _, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+parked+"/charges", c); body != `{"items":[],"next_cursor":null}`+"\n" {
		t.Errorf("parked: %s", body)
	}
}

// TestOnboardCharger: the vehicle's onboard charger bounds the power of its AC charges,
// where the place says none. The fixtures' XC40 takes 11 kW: the evening charge costs
// what a charger of 11 kW at the place would give.
func TestOnboardCharger(t *testing.T) {
	tests := []struct {
		name     string
		vin      string
		details  core.Snapshot
		min, max int64
	}{
		{"an XC40 of 11 kW", "", details("XC40", 2021, 78.012, true), 524, 579},
		// An EX30 may have the 22 kW option: nothing says it does not, and 22 kW could
		// have charged either way.
		{"an EX30, whose option is 22 kW", "YV12ZEL9XRS000001", details("EX30", 2024, 69.0, true), 476, 643},
		{"no variant recognized", "", details("EX-SIM", 2026, 80, true), 476, 643},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, c := readerEnv(t)
			place := homePlace(t)
			place.MaxPowerKW = core.Value[float64]{}
			e.settings.places[account] = []core.Place{place}
			if tt.vin != "" {
				e.reader.vehicles[account][0].VIN = tt.vin
			}
			e.reader.current[car] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: tt.details}}
			base := e.api.URL + "/api/v1/vehicles/" + car
			_, body := get(t, noFollow(), base+"/charges/2026-09-28T18:30:00.000000Z", c)
			if tt.min == 524 {
				golden(t, "charge-onboard-charger.json", body)
			}
			// The list and the statistics bound it alike.
			_, list := get(t, noFollow(), base+"/charges", c)
			_, stats := get(t, noFollow(), base+"/stats?from=2026-09-28T00:00:00Z&to=2026-09-29T00:00:00Z", c)
			for _, got := range []string{body, list, stats} {
				if want := fmt.Sprintf(`"min_minor":%d,"max_minor":%d`, tt.min, tt.max); !strings.Contains(got, want) {
					t.Errorf("want %s in %s", want, got)
				}
			}
		})
	}
}

func TestReaderErrors(t *testing.T) {
	e, c := readerEnv(t)
	e.reader.err = errors.New("boom")
	for _, path := range []string{
		"/api/v1/vehicles", "/api/v1/vehicles/" + car, "/api/v1/vehicles/" + car + "/state",
	} {
		resp, body := get(t, noFollow(), e.api.URL+path, c)
		if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
			t.Errorf("%s: %d %s", path, resp.status, body)
		}
		wantError(t, body, "internal")
	}
	// The vehicle check passes, then the event read fails.
	e.server.Reader = &failingEvents{memReader: e.reader}
	e.reader.err = nil
	for _, path := range []string{"/trips", "/charges", "/trips/2026-09-28T07:01:00Z", "/charges/2026-09-28T18:30:00Z", "/stats", "/battery"} {
		resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+path, c)
		if resp.status != http.StatusInternalServerError {
			t.Errorf("%s: %d %s", path, resp.status, body)
		}
	}
	e.server.Reader = e.reader
	e.server.States = failingStates{}
	for _, path := range []string{
		"", "/" + car, "/" + car + "/state",
		// The onboard charger bounds the costs, and the state holds the details the
		// battery's reference capacity reads.
		"/" + car + "/charges", "/" + car + "/charges/2026-09-28T18:30:00Z", "/" + car + "/stats", "/" + car + "/battery",
	} {
		if resp, _ := get(t, noFollow(), e.api.URL+"/api/v1/vehicles"+path, c); resp.status != http.StatusInternalServerError {
			t.Errorf("state of %q: %d", path, resp.status)
		}
	}
	e.sessions.err = errors.New("boom")
	resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles", c)
	if resp.status != http.StatusInternalServerError {
		t.Errorf("session check: %d", resp.status)
	}
	wantError(t, body, "internal")
}

type failingEvents struct{ *memReader }

var errEvents = errors.New("events")

func (failingEvents) ListTrips(context.Context, string, string, EventQuery) ([]core.Trip, error) {
	return nil, errEvents
}

func (failingEvents) FindTrip(context.Context, string, string, EventRef) (core.Trip, bool, error) {
	return core.Trip{}, false, errEvents
}

func (failingEvents) TripTrack(context.Context, string, string, EventRef) (Track, bool, error) {
	return Track{}, false, errEvents
}

func (failingEvents) ListCharges(context.Context, string, string, EventQuery) (PricedCharges, error) {
	return PricedCharges{}, errEvents
}

func (failingEvents) BatteryHistory(context.Context, string, string, time.Time) ([]core.TripRange, PricedCharges, error) {
	return nil, PricedCharges{}, errEvents
}

func (failingEvents) PeriodEvents(context.Context, string, string, time.Time, time.Time) (Period, error) {
	return Period{}, errEvents
}

func (failingEvents) FindCharge(context.Context, string, string, EventRef) (PricedCharges, bool, error) {
	return PricedCharges{}, false, errEvents
}

type failingStates struct{}

func (failingStates) Current(context.Context, string, string, time.Time) (core.Current, error) {
	return core.Current{}, errEvents
}

func TestCursor(t *testing.T) {
	k := EventKey{Dated: h(6, 55).Add(123 * time.Microsecond), DetectedAt: h(7, 1)}
	got, err := decodeCursor(encodeCursor(k))
	if err != nil || !got.Dated.Equal(k.Dated) || !got.DetectedAt.Equal(k.DetectedAt) {
		t.Errorf("round trip: %+v, %v", got, err)
	}
	k.Import = "aaos:42"
	if got, err := decodeCursor(encodeCursor(k)); err != nil || got.Import != k.Import {
		t.Errorf("imported: %+v, %v", got, err)
	}
	// A cursor given when the lists were ordered by start.after is a position in that
	// order: refused, not read as a date.
	for _, old := range []string{"1790578500000123.1790578860000000", "1790578500000123.1790578860000000.aaos:42"} {
		if _, err := decodeCursor(base64.RawURLEncoding.EncodeToString([]byte(old))); !errors.Is(err, errCursorOrder) {
			t.Errorf("%s: %v", old, err)
		}
	}
}

// TestConnectionOfTeslaFleet: a Tesla of the Fleet API's is read with its own credential,
// as the Owner API's, its state told: set, refused, missing.
func TestConnectionOfTeslaFleet(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		v    Vehicle
		want credentialStatus
	}{
		{Vehicle{Provider: "tesla_fleet"}, credentialSet},
		{Vehicle{Provider: "tesla_fleet", CredentialRefused: true}, credentialRefused},
		{Vehicle{Provider: "tesla_fleet", CredentialMissing: true}, credentialMissing},
	} {
		c := s.connectionOf(tc.v)
		if c.Provider != providerTeslaFleet || c.Credential != known(tc.want) || c.APIKey.ok {
			t.Errorf("%+v: %+v", tc.v, c)
		}
	}
}

// TestConnectionOfPleos: a car of the Pleos Vehicle Data API is read with its brand's
// key, whatever the brand's provider, its state told: set, refused, missing.
func TestConnectionOfPleos(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		provider string
		want     providerJSON
	}{
		{"pleos_hyundai", providerPleosHyundai},
		{"pleos_kia", providerPleosKia},
		{"pleos_genesis", providerPleosGenesis},
	} {
		for _, state := range []struct {
			v    Vehicle
			want credentialStatus
		}{
			{Vehicle{Provider: tc.provider}, credentialSet},
			{Vehicle{Provider: tc.provider, CredentialRefused: true}, credentialRefused},
			{Vehicle{Provider: tc.provider, CredentialMissing: true}, credentialMissing},
		} {
			c := s.connectionOf(state.v)
			if c.Provider != tc.want || c.Credential != known(state.want) || c.APIKey.ok {
				t.Errorf("%+v: %+v", state.v, c)
			}
		}
	}
}
