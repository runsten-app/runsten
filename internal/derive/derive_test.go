package derive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"runsten/internal/collector"
	"runsten/internal/core"
	"runsten/internal/platform/clock"
	"runsten/internal/polestar"
	"runsten/internal/simulator/scenario"
	"runsten/internal/simulator/vehicle"
	"runsten/internal/simulator/volvoapi"
	"runsten/internal/volvo"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// Each source's normalizer is one the derivation reads.
var _ = []Normalizer{volvo.Normalizer{}, polestar.Normalizer{}}

// memStore is an in-memory collector.Store and Store, with the same deduplication and
// the same uniqueness of events as PostgreSQL.
type memStore struct {
	targets  []collector.Target
	vehicles map[string]*memVehicle
}

type memVehicle struct {
	rows    map[core.Kind][]Snapshot
	hashes  map[core.Kind][]byte
	trips   []core.Trip
	charges []core.Charge
	refuels []core.Refuel
	cursor  core.Cursor
	// sessions are the charging sessions recorded, by source and start.
	sessions map[string]map[time.Time]core.ChargeSession
	// sessionCapacity is the capacity the latest sessions were given.
	sessionCapacity core.Value[core.Capacity]
}

func newMemStore(targets ...collector.Target) *memStore {
	return &memStore{targets: targets, vehicles: map[string]*memVehicle{}}
}

func (m *memStore) vehicle(id string) *memVehicle {
	v, ok := m.vehicles[id]
	if !ok {
		v = &memVehicle{rows: map[core.Kind][]Snapshot{}, hashes: map[core.Kind][]byte{}}
		m.vehicles[id] = v
	}
	return v
}

func (m *memStore) Targets(context.Context) ([]collector.Target, error) { return m.targets, nil }

func (m *memStore) SaveStatus(context.Context, collector.Status) error { return nil }

func (m *memStore) SaveCalls(context.Context, []collector.Calls) error { return nil }

func (m *memStore) Calls(context.Context, time.Time) ([]collector.Calls, error) { return nil, nil }

func (m *memStore) ConnectionKey(context.Context, string, string) (string, error) { return "", nil }

func (m *memStore) SetKeyRefused(context.Context, string, string, time.Time, bool) error { return nil }

func (m *memStore) SetMarketRefused(context.Context, string, string) error { return nil }

func (m *memStore) SaveSnapshot(_ context.Context, s collector.Snapshot) (bool, error) {
	v := m.vehicle(s.VehicleID)
	k := core.Kind{Source: s.Source, Endpoint: string(s.Endpoint)}
	rows := v.rows[k]
	if len(rows) > 0 && bytes.Equal(v.hashes[k], s.Hash) {
		rows[len(rows)-1].CheckedAt = s.FetchedAt
		return false, nil
	}
	v.hashes[k] = s.Hash
	v.rows[k] = append(rows, Snapshot{Kind: k, FetchedAt: s.FetchedAt, CheckedAt: s.FetchedAt, Payload: s.Payload})
	return true, nil
}

func (m *memStore) DerivationCursor(_ context.Context, _, vehicleID string) (core.Cursor, error) {
	return m.vehicle(vehicleID).cursor, nil
}

func (m *memStore) SnapshotsSince(_ context.Context, _, vehicleID string, from time.Time, kinds []core.Kind) ([]Snapshot, error) {
	var out []Snapshot
	for _, k := range kinds {
		rows := m.vehicle(vehicleID).rows[k]
		for i, r := range rows {
			lastBefore := !r.FetchedAt.After(from) && (i == len(rows)-1 || rows[i+1].FetchedAt.After(from))
			if lastBefore || r.FetchedAt.After(from) {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FetchedAt.Before(out[j].FetchedAt) })
	return out, nil
}

func (m *memStore) SnapshotsBetween(_ context.Context, _, vehicleID string, from, to time.Time, kinds []core.Kind, limit int) ([]Snapshot, error) {
	var out []Snapshot
	for _, k := range kinds {
		for _, r := range m.vehicle(vehicleID).rows[k] {
			if !r.FetchedAt.After(to) && !r.CheckedAt.Before(from) {
				out = append(out, r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FetchedAt.Before(out[j].FetchedAt) })
	return out[:min(limit, len(out))], nil
}

func (m *memStore) SnapshotsWithin(_ context.Context, _, vehicleID string, kinds []core.Kind, intervals []core.Interval, _ time.Duration, limit int) ([]Snapshot, error) {
	var out []Snapshot
	for _, iv := range intervals {
		for _, k := range kinds {
			for _, r := range m.vehicle(vehicleID).rows[k] {
				if r.FetchedAt.After(iv.From) && !r.FetchedAt.After(iv.To) {
					out = append(out, r)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].FetchedAt.Before(out[j].FetchedAt) })
	return out[:min(limit, len(out))], nil
}

func (m *memStore) SnapshotsIn(_ context.Context, _, vehicleID string, kinds []core.Kind, intervals []core.Interval) ([][]Snapshot, error) {
	out := make([][]Snapshot, len(intervals))
	for i, iv := range intervals {
		for _, k := range kinds {
			var last *Snapshot
			for _, r := range m.vehicle(vehicleID).rows[k] {
				if r.FetchedAt.Before(iv.To) {
					last = &r
				}
			}
			if last != nil && !last.CheckedAt.Before(iv.From) {
				out[i] = append(out[i], *last)
			}
		}
		sort.Slice(out[i], func(a, b int) bool { return out[i][a].FetchedAt.Before(out[i][b].FetchedAt) })
	}
	return out, nil
}

func (m *memStore) SaveChargeSessions(_ context.Context, _, vehicleID, source string, sessions []core.ChargeSession,
	capacity core.Value[core.Capacity],
) error {
	v := m.vehicle(vehicleID)
	v.sessionCapacity = capacity
	if v.sessions == nil {
		v.sessions = map[string]map[time.Time]core.ChargeSession{}
	}
	if v.sessions[source] == nil {
		v.sessions[source] = map[time.Time]core.ChargeSession{}
	}
	for _, s := range sessions {
		v.sessions[source][s.Start] = s
	}
	return nil
}

func (m *memStore) SaveDerivation(_ context.Context, _, vehicleID string, after time.Time, res core.Result) error {
	v := m.vehicle(vehicleID)
	var trips []core.Trip
	for _, t := range v.trips {
		if !t.DetectedAt.After(after) {
			trips = append(trips, t)
		}
	}
	var charges []core.Charge
	for _, c := range v.charges {
		if !c.DetectedAt.After(after) {
			charges = append(charges, c)
		}
	}
	var refuels []core.Refuel
	for _, r := range v.refuels {
		if !r.DetectedAt.After(after) {
			refuels = append(refuels, r)
		}
	}
	trips = append(trips, res.Trips...)
	charges = append(charges, res.Charges...)
	refuels = append(refuels, res.Refuels...)
	seen := map[time.Time]bool{}
	for _, t := range trips {
		if seen[t.DetectedAt] {
			return fmt.Errorf("duplicate trip detected at %v", t.DetectedAt)
		}
		seen[t.DetectedAt] = true
	}
	clear(seen)
	for _, c := range charges {
		if seen[c.DetectedAt] {
			return fmt.Errorf("duplicate charge detected at %v", c.DetectedAt)
		}
		seen[c.DetectedAt] = true
	}
	clear(seen)
	for _, r := range refuels {
		if seen[r.DetectedAt] {
			return fmt.Errorf("duplicate refuel detected at %v", r.DetectedAt)
		}
		seen[r.DetectedAt] = true
	}
	v.trips, v.charges, v.refuels, v.cursor = trips, charges, refuels, res.Cursor
	return nil
}

// play runs the collector against a scenario of the repository, with incremental
// derivation after each pass, until the given time past the scenario start day. Each
// call has its own simulator, clock and store: the package's tests run in parallel, as
// they replay days of polling and are the slowest of the module under the race detector.
func play(t *testing.T, file string, until time.Duration) (*memStore, *Deriver, time.Time) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../scenarios", file)) //nolint:gosec // repository file
	if err != nil {
		t.Fatal(err)
	}
	sc, err := scenario.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	sim, err := scenario.NewSimulation(sc, vehicle.DefaultUploadPolicy())
	if err != nil {
		t.Fatal(err)
	}
	limits := volvoapi.DefaultLimits()
	if q := sc.API.DailyQuota; q != nil {
		limits.DailyQuota = *q
	}
	var faults volvoapi.Faults
	for _, o := range sc.API.Outages {
		faults.Outages = append(faults.Outages, volvoapi.Outage{From: sc.Start.Add(o.After), To: sc.Start.Add(o.After + o.Duration)})
	}
	clk := clock.NewManual(sc.Start)
	srv := httptest.NewServer(volvoapi.NewHandler([]volvoapi.Source{sim}, clk, limits, faults, volvoapi.DefaultOAuth()))
	t.Cleanup(srv.Close)

	st := newMemStore(collector.Target{AccountID: "a", VehicleID: "v", VIN: sc.VIN, ConnectionID: "c"})
	d := New(st, volvo.Normalizer{}, core.DefaultParams(), simCatalog{}, quiet)
	c := collector.New(volvo.NewClient(srv.URL, "key", srv.Client()), st, fixedToken{}, clk, collector.DefaultIntervals(), collector.DefaultQuota(), quiet, nil, d)
	day := sc.Start.Truncate(24 * time.Hour)
	for clk.Now().Before(day.Add(until)) {
		if err := c.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		clk.Advance(15 * time.Second)
	}
	return st, d, day
}

// simCatalog knows the simulator's vehicle of 80 kWh, the capacity of most scenarios,
// with a net capacity equal to it: the energies stay those of the scenarios, and rest on
// the catalog. The 107 kWh of long-trip-dc is not in it.
type simCatalog struct{}

func (simCatalog) NetCapacity(context.Context, string, string) (core.NetCapacity, error) {
	return func(n core.Snapshot) (float64, bool) {
		return 80, n.Family.V == "EX-SIM" && n.CapacityKWh.V == 80
	}, nil
}

// fixedToken is a collector.TokenSource with a token that never expires.
type fixedToken struct{}

func (fixedToken) Token(context.Context, string, string) (string, error) { return "token", nil }

func (fixedToken) Refresh(context.Context, string, string, string) (string, error) {
	return "token", nil
}
func (fixedToken) KeepAlive(context.Context) error { return nil }

// checkRebuild checks that a rebuild from the whole history gives exactly the events
// derived incrementally, and that rebuilding again changes nothing.
func checkRebuild(t *testing.T, st *memStore, d *Deriver) {
	t.Helper()
	checkRebuildOf(t, st, d, "v")
}

// checkRebuildOf is checkRebuild for the vehicle of ID id.
func checkRebuildOf(t *testing.T, st *memStore, d *Deriver, id string) {
	t.Helper()
	v := st.vehicle(id)
	trips, charges, refuels := v.trips, v.charges, v.refuels
	for range 2 {
		if _, err := d.Rebuild(context.Background(), "a", id); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(v.trips, trips) {
			t.Errorf("rebuilt trips differ:\nincremental %+v\nrebuilt     %+v", trips, v.trips)
		}
		if !reflect.DeepEqual(v.charges, charges) {
			t.Errorf("rebuilt charges differ:\nincremental %+v\nrebuilt     %+v", charges, v.charges)
		}
		if !reflect.DeepEqual(v.refuels, refuels) {
			t.Errorf("rebuilt refuels differ:\nincremental %+v\nrebuilt     %+v", refuels, v.refuels)
		}
	}
}

func near(v core.Value[float64], want, tol float64) bool { return v.OK && math.Abs(v.V-want) <= tol }

func at(p core.Value[core.Position], lat, lon float64) bool {
	return p.OK && math.Abs(p.V.Lat-lat) < 1e-6 && math.Abs(p.V.Lon-lon) < 1e-6
}

func within(ts, from, to time.Time) bool { return !ts.Before(from) && !ts.After(to) }

var (
	home = core.Position{Lat: 45.7640, Lon: 4.8357}
	work = core.Position{Lat: 45.7797, Lon: 4.9270}
)

func logEvents(t *testing.T, st *memStore) {
	t.Helper()
	v := st.vehicle("v")
	for _, tr := range v.trips {
		t.Logf("trip: %+v", tr)
	}
	for _, c := range v.charges {
		t.Logf("charge: %+v", c)
	}
	for _, r := range v.refuels {
		t.Logf("refuel: %+v", r)
	}
}

// TestCommute: home → work 07:00–07:40 (32 km), work → home 16:40–17:25 (33 km), AC
// charge from 18:25 up to 80 %.
func TestCommute(t *testing.T) {
	t.Parallel()
	st, d, day := play(t, "commute.yaml", 23*time.Hour+30*time.Minute)
	logEvents(t, st)
	v := st.vehicle("v")
	h := func(hh, mm int) time.Time {
		return day.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
	}

	if len(v.trips) != 2 {
		t.Fatalf("%d trips, want 2", len(v.trips))
	}
	for i, want := range []struct {
		km               float64
		from, to         core.Position
		start, end       time.Time
		startSoC, endSoC float64
	}{
		{32, home, work, h(7, 0), h(7, 40), 62, 54},
		{33, work, home, h(16, 40), h(17, 25), 54, 47},
	} {
		tr := v.trips[i]
		if tr.Reconstructed {
			t.Errorf("trip %d reconstructed", i)
		}
		if !near(tr.DistanceKm, want.km, 1) {
			t.Errorf("trip %d: distance %+v, want ≈ %v", i, tr.DistanceKm, want.km)
		}
		if !at(tr.From, want.from.Lat, want.from.Lon) || !at(tr.To, want.to.Lat, want.to.Lon) {
			t.Errorf("trip %d: from %+v to %+v", i, tr.From, tr.To)
		}
		if !within(want.start, tr.Start.After, tr.Start.Before) || !within(want.end, tr.End.After, tr.End.Before) {
			t.Errorf("trip %d: start %+v, end %+v; actual %v → %v", i, tr.Start, tr.End, want.start, want.end)
		}
		// Parked, the engine is read every 10 minutes; driving, every minute.
		if tr.Start.Before.Sub(tr.Start.After) > 10*time.Minute || tr.End.Before.Sub(tr.End.After) > 2*time.Minute {
			t.Errorf("trip %d: bounds too wide: %+v, %+v", i, tr.Start, tr.End)
		}
		if !near(tr.StartSoC, want.startSoC, 1) || !near(tr.EndSoC, want.endSoC, 1) {
			t.Errorf("trip %d: SoC %+v → %+v", i, tr.StartSoC, tr.EndSoC)
		}
		// 18 kWh/100 km: 5.8 and 5.9 kWh, within a SoC point (0.8 kWh) of rounding.
		if !near(tr.EnergyKWh, want.km*0.18, 1) {
			t.Errorf("trip %d: energy %+v", i, tr.EnergyKWh)
		}
		if !near(tr.TripMeterKm, want.km, 1) || !tr.ConsumptionKWhPer100km.OK {
			t.Errorf("trip %d: trip meter %+v, consumption %+v", i, tr.TripMeterKm, tr.ConsumptionKWhPer100km)
		}
		if tr.Capacity != fromCatalog {
			t.Errorf("trip %d: capacity %+v", i, tr.Capacity)
		}
	}

	if len(v.charges) != 1 {
		t.Fatalf("%d charges, want 1", len(v.charges))
	}
	c := v.charges[0]
	if c.Reconstructed || !c.Type.OK || c.Type.V != core.AC {
		t.Errorf("charge type %+v, reconstructed %v", c.Type, c.Reconstructed)
	}
	if !near(c.EndSoC, 80, 0) || !near(c.TargetSoC, 80, 0) || !near(c.StartSoC, 47, 1) {
		t.Errorf("charge SoC %+v → %+v, target %+v", c.StartSoC, c.EndSoC, c.TargetSoC)
	}
	if !within(h(18, 25), c.Start.After, c.Start.Before) || !at(c.Position, home.Lat, home.Lon) {
		t.Errorf("charge start %+v at %+v", c.Start, c.Position)
	}
	// 33 points of 80 kWh: 26.4 kWh. The power integral misses the time before the
	// charge was seen (up to one parked interval): it is lower, never higher.
	if !near(c.EnergySoCKWh, 26.4, 0.8) || c.Capacity != fromCatalog {
		t.Errorf("energy by SoC: %+v, capacity %+v", c.EnergySoCKWh, c.Capacity)
	}
	if !c.EnergyPowerKWh.OK || c.EnergyPowerKWh.V > c.EnergySoCKWh.V+0.8 || c.EnergyPowerKWh.V < c.EnergySoCKWh.V-7.4*10/60-0.8 {
		t.Errorf("energy by power: %+v, by SoC %+v", c.EnergyPowerKWh, c.EnergySoCKWh)
	}
	// The span covers the whole integral (the charge stays below MaxSpanSoC); the
	// odometer is the one the readings knew at its end.
	if !c.Span.OK || math.Abs(c.Span.V.EnergyKWh-c.EnergyPowerKWh.V) > 0.1 {
		t.Errorf("span %+v of the integral %+v", c.Span, c.EnergyPowerKWh)
	}
	if !near(c.OdometerKm, 12465, 1) {
		t.Errorf("odometer %+v", c.OdometerKm)
	}
	checkRebuild(t, st, d)
}

var fromCatalog = core.Value[core.Capacity]{V: core.Capacity{KWh: 80, Source: core.CapacityCatalogNet}, OK: true}

// TestMissedTrip: the API is down for the whole trip. The odometer and the position read
// afterwards reveal a reconstructed trip, home → work.
func TestMissedTrip(t *testing.T) {
	t.Parallel()
	st, d, day := play(t, "missed-trip.yaml", 21*time.Hour)
	logEvents(t, st)
	v := st.vehicle("v")
	if len(v.trips) != 1 || len(v.charges) != 0 {
		t.Fatalf("%d trips, %d charges; want 1 trip", len(v.trips), len(v.charges))
	}
	tr := v.trips[0]
	if !tr.Reconstructed || !near(tr.DistanceKm, 32, 1) {
		t.Errorf("reconstructed %v, distance %+v", tr.Reconstructed, tr.DistanceKm)
	}
	if !at(tr.From, home.Lat, home.Lon) || !at(tr.To, work.Lat, work.Lon) {
		t.Errorf("from %+v to %+v", tr.From, tr.To)
	}
	// Not seen: somewhere between the last reading before the outage and the arrival
	// timestamp of the position.
	if tr.Start != tr.End || !within(day.Add(7*time.Hour), tr.Start.After, tr.Start.Before) ||
		!within(day.Add(7*time.Hour+40*time.Minute), tr.Start.After, tr.Start.Before) {
		t.Errorf("bounds %+v, %+v", tr.Start, tr.End)
	}
	if !near(tr.StartSoC, 62, 0) || !near(tr.EndSoC, 55, 1) || !tr.EnergyKWh.OK {
		t.Errorf("SoC %+v → %+v, energy %+v", tr.StartSoC, tr.EndSoC, tr.EnergyKWh)
	}
	if tr.TripMeterKm.OK {
		t.Error("trip meter attached to a reconstructed trip")
	}
	checkRebuild(t, st, d)
}

// TestLongTripDC: Lyon → service area (280 km), DC charge up to 80 %, service area →
// Marseille (180 km). The ex90-like profile uploads no charging power.
func TestLongTripDC(t *testing.T) {
	t.Parallel()
	st, d, _ := play(t, "long-trip-dc.yaml", 21*time.Hour)
	logEvents(t, st)
	v := st.vehicle("v")
	if len(v.trips) != 2 || len(v.charges) != 1 {
		t.Fatalf("%d trips, %d charges; want 2 and 1", len(v.trips), len(v.charges))
	}
	for i, km := range []float64{280, 180} {
		if tr := v.trips[i]; tr.Reconstructed || !near(tr.DistanceKm, km, 1) {
			t.Errorf("trip %d: reconstructed %v, distance %+v", i, tr.Reconstructed, tr.DistanceKm)
		}
	}
	// The vehicle leaves the second the charge is done: the next reading already shows
	// 79 %, and nothing says 80 was reached but the target.
	c := v.charges[0]
	if c.Reconstructed || !c.Type.OK || c.Type.V != core.DC || !near(c.EndSoC, 80, 1) || !near(c.TargetSoC, 80, 0) {
		t.Errorf("charge %+v", c)
	}
	if !c.EnergySoCKWh.OK || c.EnergyPowerKWh.OK {
		t.Errorf("energy by SoC %+v, by power %+v: only the SoC estimate can exist", c.EnergySoCKWh, c.EnergyPowerKWh)
	}
	// A vehicle the catalog does not know: the API's capacity.
	if want := (core.Capacity{KWh: 107, Source: core.CapacityAPI}); c.Capacity.V != want || v.trips[0].Capacity.V != want {
		t.Errorf("capacities %+v, %+v", c.Capacity, v.trips[0].Capacity)
	}
	// The trip ends where the charge starts: its SoC is the arrival SoC, not the charged one.
	if !near(v.trips[0].EndSoC, c.StartSoC.V, 1) || !c.Start.After.Before(v.trips[1].Start.Before) {
		t.Errorf("trip 1 ends at %+v, charge starts at %+v", v.trips[0].EndSoC, c.StartSoC)
	}
	checkRebuild(t, st, d)
}

// TestInProgress reads the commute's AC charge while it charges: open, with what it
// added so far, then, once over, the derived charge of the same ID.
func TestInProgress(t *testing.T) {
	t.Parallel()
	st, d, _ := play(t, "commute.yaml", 19*time.Hour)
	net, _ := simCatalog{}.NetCapacity(context.Background(), "a", "v")
	open, err := d.InProgress(context.Background(), "a", "v", net)
	if err != nil || !open.OK {
		t.Fatalf("in progress %+v, %v", open, err)
	}
	c := open.V
	if len(st.vehicle("v").charges) != 0 || c.Reconstructed || !c.Type.OK || c.Type.V != core.AC ||
		!near(c.PowerW, 7400, 400) || !c.EnergyPowerKWh.OK || !c.EnergySoCKWh.OK || c.Capacity.V.Source != core.CapacityCatalogNet ||
		!c.End.Before.After(c.Start.Before) || !at(c.Position, home.Lat, home.Lon) {
		t.Errorf("in progress %+v", c)
	}
	st, d, _ = play(t, "commute.yaml", 23*time.Hour+30*time.Minute)
	if over, err := d.InProgress(context.Background(), "a", "v", net); err != nil || over.OK {
		t.Errorf("over: in progress %+v, %v", over, err)
	}
	if got := st.vehicle("v").charges; len(got) != 1 || !got[0].DetectedAt.Equal(c.DetectedAt) || got[0].Start != c.Start {
		t.Errorf("derived %+v, in progress %+v", got, c)
	}
}

// TestReadings reads the energy states of the commute's AC charge: each read within its
// bounds, in order, the power at the charger's while it charges.
func TestReadings(t *testing.T) {
	t.Parallel()
	st, d, _ := play(t, "commute.yaml", 23*time.Hour+30*time.Minute)
	c := st.vehicle("v").charges[0]
	got, err := d.Readings(context.Background(), "a", "v", c.Start.After, c.End.Before, 10_000)
	if err != nil || len(got) < 10 {
		t.Fatalf("%d readings, %v", len(got), err)
	}
	var peak float64
	for i, r := range got {
		// Volvo's API reads the car as it drives: none of its readings freezes.
		if r.Snapshot.Covers&core.FieldSoC == 0 || r.CheckedAt.Before(c.Start.After) || r.FetchedAt.After(c.End.Before) ||
			r.MayFreeze {
			t.Errorf("reading %d: %+v", i, r)
		}
		if i > 0 && !got[i-1].FetchedAt.Before(r.FetchedAt) {
			t.Errorf("reading %d out of order", i)
		}
		if r.Snapshot.PowerW.OK {
			peak = max(peak, r.Snapshot.PowerW.V)
		}
	}
	if peak < 7000 || peak > 7400 {
		t.Errorf("peak power %v W: the charge's 7.4 kW", peak)
	}
	if few, _ := d.Readings(context.Background(), "a", "v", c.Start.After, c.End.Before, 3); len(few) != 3 {
		t.Errorf("limit 3: %d readings", len(few))
	}
}

// TestLowSince: walking back in windows of the energy kinds finds the start that
// core.LowSince finds in the whole history, at every hour of a day and every threshold.
func TestLowSince(t *testing.T) {
	t.Parallel()
	_, d, day := play(t, "commute.yaml", 24*time.Hour)
	ctx := context.Background()
	from := day.Add(-time.Hour)
	lows := 0
	for h := time.Duration(1); h <= 24; h++ {
		at := day.Add(h * time.Hour)
		records, err := d.Records(ctx, "a", "v", from)
		if err != nil {
			t.Fatal(err)
		}
		records = slices.DeleteFunc(records, func(r core.Record) bool { return r.FetchedAt.After(at) })
		for threshold := 5.0; threshold <= 100; threshold += 5 {
			want := core.LowSince(records, threshold)
			got, err := d.LowSince(ctx, "a", "v", from, at, threshold)
			if err != nil || !got.Equal(want) {
				t.Errorf("at %s, under %v: %s, %v, want %s", at.Format(time.TimeOnly), threshold, got, err, want)
			}
			if !want.IsZero() {
				lows++
			}
		}
	}
	if lows == 0 {
		t.Error("no episode under a threshold: the test proves nothing")
	}
}

// lowNorm reads {"soc": n} or {"range": n} from one energy kind of each.
type lowNorm struct{ Normalizer }

var (
	lowSoC   = core.Kind{Source: "low", Endpoint: "soc"}
	lowRange = core.Kind{Source: "low", Endpoint: "range"}
)

func (lowNorm) EnergyKinds() []core.Kind { return []core.Kind{lowSoC, lowRange} }
func (lowNorm) StateKinds() []core.Kind  { return nil }
func (lowNorm) Normalize(k core.Kind, raw []byte) (core.Snapshot, error) {
	var v struct {
		SoC   *float64 `json:"soc"`
		Range *float64 `json:"range"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return core.Snapshot{}, err //nolint:wrapcheck // a test's
	}
	switch {
	case v.SoC != nil:
		return core.Snapshot{Covers: core.FieldSoC, SoC: core.Some(*v.SoC, time.Time{})}, nil
	case v.Range != nil:
		return core.Snapshot{Covers: core.FieldRange, RangeKm: core.Some(*v.Range, time.Time{})}, nil
	}
	return core.Snapshot{}, fmt.Errorf("%s: nothing read", k)
}

// TestLowSinceRetainedRow: a response read again for a day (a range kept from its first
// reading) moves no window back over the rise that ended the episode before.
func TestLowSinceRetainedRow(t *testing.T) {
	t.Parallel()
	h := func(n int) time.Time {
		return time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Hour)
	}
	st := newMemStore()
	row := func(k core.Kind, fetched, checked time.Time, payload string) Snapshot {
		return Snapshot{Kind: k, FetchedAt: fetched, CheckedAt: checked, Payload: []byte(payload)}
	}
	st.vehicle("v").rows[lowSoC] = []Snapshot{
		row(lowSoC, h(-30), h(-30), `{"soc": 10}`), // an earlier episode
		row(lowSoC, h(4), h(4), `{"soc": 50}`),     // the rise that ended it
		row(lowSoC, h(8), h(24), `{"soc": 10}`),    // the episode in progress
	}
	st.vehicle("v").rows[lowRange] = []Snapshot{row(lowRange, h(0), h(24), `{"range": 40}`)}
	d := New(st, lowNorm{}, core.DefaultParams(), nil, quiet)
	if got, err := d.LowSince(context.Background(), "a", "v", h(-48), h(24), 20); err != nil || !got.Equal(h(8)) {
		t.Errorf("LowSince = %s, %v, want %s", got, err, h(8))
	}
}

// TestLowSinceDense: a window holding more responses than are read at once is halved
// until it fits, and the walk finds the start core.LowSince finds in the whole history.
func TestLowSinceDense(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	st := newMemStore()
	var rows []Snapshot
	var records []core.Record
	// A reading every 2 seconds over 4 hours: above the threshold, then under it for the
	// last hour, with a reading at it 90 minutes before the end.
	for i := range 7200 {
		fetched := at.Add(-4 * time.Hour).Add(time.Duration(i+1) * 2 * time.Second)
		soc := 30.0
		switch left := at.Sub(fetched); {
		case left == 90*time.Minute:
			soc = 20
		case left < time.Hour:
			soc = 15
		}
		payload := fmt.Sprintf(`{"soc": %v}`, soc)
		rows = append(rows, Snapshot{Kind: lowSoC, FetchedAt: fetched, CheckedAt: fetched, Payload: []byte(payload)})
		records = append(records, core.Record{
			FetchedAt: fetched, CheckedAt: fetched,
			Snapshot: core.Snapshot{Covers: core.FieldSoC, SoC: core.Some(soc, time.Time{})},
		})
	}
	st.vehicle("v").rows[lowSoC] = rows
	d := New(st, lowNorm{}, core.DefaultParams(), nil, quiet)
	for _, threshold := range []float64{10, 16, 20, 25, 40} {
		want := core.LowSince(records, threshold)
		if got, err := d.LowSince(context.Background(), "a", "v", at.Add(-30*24*time.Hour), at, threshold); err != nil || !got.Equal(want) {
			t.Errorf("under %v: %s, %v, want %s", threshold, got, err, want)
		}
	}
}

// TestQuotaExhausted documents what survives a quota of 150 calls per day and per API.
//
// Connected Vehicle (engine, odometer) runs out late in the morning and Energy during
// the charge; Location never does. The morning trip is observed. Until the quotas reset at
// midnight UTC, the return trip is invisible (no odometer) and the charge stays open
// (its end is not seen). After midnight the odometer reveals the return trip,
// reconstructed from work to home, and the end of the charge is read.
func TestQuotaExhausted(t *testing.T) {
	t.Parallel()
	st, _, day := play(t, "quota-exhausted.yaml", 21*time.Hour)
	logEvents(t, st)
	v := st.vehicle("v")
	if len(v.trips) != 1 || v.trips[0].Reconstructed || !near(v.trips[0].DistanceKm, 32, 1) {
		t.Fatalf("at 21:00: trips %+v, want the observed morning trip only", v.trips)
	}
	if len(v.charges) != 0 {
		t.Fatalf("at 21:00: charges %+v, want none (still open)", v.charges)
	}

	st, d, _ := play(t, "quota-exhausted.yaml", 25*time.Hour)
	logEvents(t, st)
	v = st.vehicle("v")
	if len(v.trips) != 2 || len(v.charges) != 1 {
		t.Fatalf("after midnight: %d trips, %d charges; want 2 and 1", len(v.trips), len(v.charges))
	}
	back := v.trips[1]
	if !back.Reconstructed || !near(back.DistanceKm, 33, 1) || !at(back.From, work.Lat, work.Lon) || !at(back.To, home.Lat, home.Lon) {
		t.Errorf("return trip %+v", back)
	}
	// Bounded by the last odometer reading of the morning and the arrival timestamp of
	// the position, read by the Location API all day long.
	if !within(day.Add(16*time.Hour+40*time.Minute), back.Start.After, back.End.Before) || back.End.Before.After(day.Add(17*time.Hour+30*time.Minute)) {
		t.Errorf("return trip bounds %+v", back.End)
	}
	// Its SoC ends before the charge, not after.
	if !near(back.EndSoC, 47, 1) {
		t.Errorf("return trip SoC %+v → %+v", back.StartSoC, back.EndSoC)
	}
	c := v.charges[0]
	if c.Reconstructed || !near(c.EndSoC, 80, 0) || !near(c.EnergySoCKWh, 26.4, 0.8) {
		t.Errorf("charge %+v", c)
	}
	// The end of the charge was not seen: its bounds span the blocked period, narrowed by
	// the vehicle timestamp of the "done" status.
	if c.End.Before.After(day.Add(22*time.Hour)) || c.End.After.After(day.Add(20*time.Hour)) {
		t.Errorf("charge end %+v", c.End)
	}
	if !c.EnergyPowerKWh.OK || c.EnergyPowerKWh.V >= c.EnergySoCKWh.V {
		t.Errorf("power estimate %+v covers only the observed part", c.EnergyPowerKWh)
	}
	checkRebuild(t, st, d)
}

// TestCurrent: at the end of the commute day, the vehicle is parked at home, charged
// to 80 %.
func TestCurrent(t *testing.T) {
	t.Parallel()
	_, d, day := play(t, "commute.yaml", 23*time.Hour)
	now := day.Add(23 * time.Hour)
	c, err := d.Current(context.Background(), "a", "v", now)
	if err != nil {
		t.Fatal(err)
	}
	s := c.Snapshot
	if !near(s.SoC, 80, 0) || !s.Engine.OK || s.Engine.V != core.EngineStopped || !at(s.Position, home.Lat, home.Lon) ||
		!near(s.OdometerKm, 12465, 1) {
		t.Errorf("current = %+v", s)
	}
	if fetched, checked := c.Read(core.FieldSoC); fetched.After(checked) || checked.After(now) || now.Sub(checked) > 10*time.Minute {
		t.Errorf("SoC read at %s, checked at %s", fetched, checked)
	}
	if !c.CheckedAt().After(now.Add(-10 * time.Minute)) {
		t.Errorf("checked at %s", c.CheckedAt())
	}
	// The doors and windows, which the derivation does not read: parked after a drive,
	// locked and closed.
	if dr, w := s.Doors, s.Windows; !dr.OK || !dr.V.Locked.OK || !dr.V.Locked.V || dr.V.Tailgate.V != core.Closed ||
		!w.OK || w.V.Sunroof.V != core.Closed {
		t.Errorf("doors %+v, windows %+v", dr, w)
	}
	if fetched, _ := c.Read(core.FieldDoors); fetched.IsZero() {
		t.Error("doors never read")
	}
	// Before any snapshot: nothing known.
	if c, err := d.Current(context.Background(), "a", "v", day); err != nil || c.Snapshot.Covers != 0 {
		t.Errorf("before the first pass: %+v, %v", c.Snapshot, err)
	}
	if _, err := New(&scriptedStore{snapErr: errors.New("boom")}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet).Current(context.Background(), "a", "v", now); err == nil {
		t.Error("store error ignored")
	}
}

// TestCurrentIn: each interval is read on its own, and an interval the store answers
// nothing for knows nothing.
func TestCurrentIn(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	energy := Snapshot{
		Kind: core.Kind{Source: volvo.Source, Endpoint: string(volvo.EnergyState)}, FetchedAt: at, CheckedAt: at,
		Payload: []byte(`{"batteryHealth":{"status":"OK","value":96.5,"unit":"percentage","updatedAt":"2026-10-15T12:00:00Z"}}`),
	}
	ivs := []core.Interval{{From: at.AddDate(0, -1, 0), To: at}, {From: at, To: at.AddDate(0, 1, 0)}}
	d := New(&scriptedStore{snaps: []Snapshot{energy}}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
	got, err := d.CurrentIn(context.Background(), "a", "v", ivs)
	if err != nil || len(got) != 2 {
		t.Fatalf("%d states, %v", len(got), err)
	}
	for i, c := range got {
		if h := c.Snapshot.StateOfHealthPct; !h.OK || h.V != 96.5 {
			t.Errorf("interval %d: state of health %+v", i, h)
		}
	}
	empty := New(&scriptedStore{}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
	if got, err := empty.CurrentIn(context.Background(), "a", "v", ivs); err != nil || got[0].Snapshot.Covers != 0 {
		t.Errorf("without a reading: %+v, %v", got, err)
	}
	failing := New(&scriptedStore{snapErr: errors.New("boom")}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
	if _, err := failing.CurrentIn(context.Background(), "a", "v", ivs); err == nil {
		t.Error("store error ignored")
	}
}

// TestOpenSince: parked at home unlocked, its tailgate open, the vehicle stands open from
// a reading after its arrival on; the doors are read every rare interval, the engine
// every parked one, so the run starts within an hour of it. Locked and closed, never.
func TestOpenSince(t *testing.T) {
	t.Parallel()
	_, d, day := play(t, "left-open.yaml", 5*time.Hour)
	arrived := day.Add(time.Hour + 12*time.Minute + 20*time.Minute + 12*time.Minute)
	now := day.Add(5 * time.Hour)
	since, err := d.OpenSince(context.Background(), "a", "v", now.Add(-10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if since.Before(arrived) || since.After(arrived.Add(time.Hour+10*time.Minute)) {
		t.Errorf("open since %s, want within an hour of %s", since, arrived)
	}
	_, d, day = play(t, "commute.yaml", 23*time.Hour)
	if since, err := d.OpenSince(context.Background(), "a", "v", day.Add(23*time.Hour-10*time.Minute)); err != nil || !since.IsZero() {
		t.Errorf("commute: open since %s, %v; want never", since, err)
	}
	if _, err := New(&scriptedStore{snapErr: errors.New("boom")}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet).OpenSince(context.Background(), "a", "v", day); err == nil {
		t.Error("store error ignored")
	}
}

// TestEX30CapacityEstimate: the EX30's SoC runs over its usable 64 kWh, and the power
// it reports is the one entering the battery: the power estimate of its AC charge
// comes back at the usable capacity, within the rounding of an integer SoC at both
// ends of the span.
// TestBatteryScenario: the battery scenario gives the battery page its current capacity,
// one estimate per charge, each near the usable 64 kWh.
func TestBatteryScenario(t *testing.T) {
	t.Parallel()
	st, d, _ := play(t, "battery.yaml", 30*time.Hour)
	v := st.vehicle("v")
	checkRebuild(t, st, d)
	reference := core.Value[core.Capacity]{V: core.Capacity{KWh: 64, Source: core.CapacityCatalogNet}, OK: true}
	got, err := core.CapacityTrend(v.charges, nil, core.TripRanges(v.trips), reference, core.DefaultParams(), core.DefaultCapacityParams(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Estimates) != 6 || !got.Current.OK || got.Excluded != (core.CapacityExcluded{}) {
		t.Fatalf("%d estimates, current %+v, excluded %+v: want six, and a current capacity", len(got.Estimates), got.Current, got.Excluded)
	}
	for _, e := range got.Estimates {
		if math.Abs(e.CapacityKWh-64) > 64*0.03 {
			t.Errorf("estimate %.2f kWh, want 64 within 3 %%", e.CapacityKWh)
		}
	}
}

func TestEX30CapacityEstimate(t *testing.T) {
	t.Parallel()
	st, d, _ := play(t, "ex30.yaml", 23*time.Hour+30*time.Minute)
	v := st.vehicle("v")
	if len(v.charges) != 1 || !v.charges[0].Span.OK {
		t.Fatalf("charges %+v, want one with a span", v.charges)
	}
	checkRebuild(t, st, d)
	reference := core.Value[core.Capacity]{V: core.Capacity{KWh: 64, Source: core.CapacityCatalogNet}, OK: true}
	got, err := core.CapacityTrend(v.charges, nil, core.TripRanges(v.trips), reference, core.DefaultParams(), core.DefaultCapacityParams(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Estimates) != 1 || got.Estimates[0].Source != core.EstimatePower || got.Excluded != (core.CapacityExcluded{}) {
		t.Fatalf("estimates %+v, excluded %+v, want the power one", got.Estimates, got.Excluded)
	}
	if kwh := got.Estimates[0].CapacityKWh; math.Abs(kwh-64) > 64*0.03 {
		t.Errorf("estimate %.2f kWh, want 64 within 3 %%", kwh)
	}
}
