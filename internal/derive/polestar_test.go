package derive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"runsten/internal/collector"
	"runsten/internal/collector/polestarsource"
	"runsten/internal/core"
	"runsten/internal/platform/clock"
	"runsten/internal/polestar"
	"runsten/internal/simulator/polestarapi"
	"runsten/internal/simulator/scenario"
	"runsten/internal/simulator/vehicle"
	"runsten/internal/simulator/volvoapi"
	"runsten/internal/volvo"
)

func (m *memStore) SetCredentialRefused(context.Context, string, string, time.Time) error { return nil }

func (m *memStore) SetUnshared(context.Context, string, string) error { return nil }

// playFleet runs the collector against scenarios of the repository, one vehicle each,
// under one account: those of brand polestar on the simulated Data Portal (vehicle IDs
// p, p2…, read with the simulator's credential), the others on the simulated Volvo API
// (v, v2…). The events are derived incrementally after each pass, until the given time
// past the first scenario's start day.
func playFleet(t *testing.T, until time.Duration, files ...string) (*memStore, *Deriver, time.Time) {
	t.Helper()
	var scs []*scenario.Scenario
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join("../../scenarios", f)) //nolint:gosec // repository file
		if err != nil {
			t.Fatal(err)
		}
		sc, err := scenario.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		scs = append(scs, sc)
	}
	fleet, err := scenario.NewFleet(scs, vehicle.DefaultUploadPolicy())
	if err != nil {
		t.Fatal(err)
	}
	var (
		volvos    []volvoapi.Source
		polestars []polestarapi.Source
		targets   []collector.Target
	)
	t0 := fleet.Start()
	for _, sim := range fleet.Simulations() {
		if sim.Brand() == scenario.BrandPolestar {
			polestars = append(polestars, sim)
			targets = append(targets, collector.Target{
				AccountID: "a", VehicleID: vehicleID("p", len(polestars)), VIN: sim.VIN(), ConnectionID: "pc",
				Provider: polestar.Source, CredentialSetAt: t0,
			})
			continue
		}
		volvos = append(volvos, sim)
		targets = append(targets, collector.Target{AccountID: "a", VehicleID: vehicleID("v", len(volvos)), VIN: sim.VIN(), ConnectionID: "c"})
	}
	clk := clock.NewManual(t0)
	cred := polestarapi.DevCredential()
	mux := http.NewServeMux()
	mux.Handle(polestarapi.Prefix, polestarapi.NewHandler(polestars, clk, cred, polestarapi.DefaultLimits(), polestarapi.DefaultBehavior()))
	mux.Handle("/", volvoapi.NewHandler(volvos, clk, volvoapi.DefaultLimits(), volvoapi.Faults{}, volvoapi.DefaultOAuth()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	st := newMemStore(targets...)
	d := New(st, Sources(volvo.Normalizer{}, polestar.Normalizer{}), core.DefaultParams(), fleetCatalog{}, quiet)
	c := collector.New(volvo.NewClient(srv.URL, "key", srv.Client()), st, fixedToken{}, clk, collector.DefaultIntervals(),
		collector.DefaultQuota(), quiet, nil, d)
	ps := polestarsource.New(polestar.NewClient(srv.URL+polestarapi.Prefix, srv.Client()),
		func(context.Context, string, string) (polestar.Credential, error) {
			return polestar.Credential{ClientID: cred.ClientID, ClientSecret: cred.ClientSecret, AccountID: cred.AccountID}, nil
		})
	c.AddSource(ps, st)
	day := t0.Truncate(24 * time.Hour)
	for clk.Now().Before(day.Add(until)) {
		if err := c.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		clk.Advance(15 * time.Second)
	}
	return st, d, day
}

func vehicleID(prefix string, n int) string {
	if n == 1 {
		return prefix
	}
	return prefix + strconv.Itoa(n)
}

// fleetCatalog is simCatalog, and knows a Polestar by its brand alone, as the catalog
// knows the variant its user chose (the Data Portal tells no family): 79 kWh, the
// usable capacity of polestar2.
type fleetCatalog struct{}

func (fleetCatalog) NetCapacity(ctx context.Context, accountID, vehicleID string) (core.NetCapacity, error) {
	sim, _ := simCatalog{}.NetCapacity(ctx, accountID, vehicleID)
	return func(n core.Snapshot) (float64, bool) {
		if n.Brand.V == polestar.Brand && !n.Family.OK {
			return 79, true
		}
		return sim(n)
	}, nil
}

// Where the demonstration Polestar goes, and the net capacity its derivation rests on.
var (
	psHome    = core.Position{Lat: 57.6890, Lon: 11.9746}
	psWork    = core.Position{Lat: 57.7210, Lon: 12.0400}
	psCharger = core.Position{Lat: 57.7075, Lon: 11.9668}
	psNet     = core.Value[core.Capacity]{V: core.Capacity{KWh: 79, Source: core.CapacityCatalogNet}, OK: true}
)

// TestPolestarDay: the demonstration Polestar's day, read through the Data Portal: home
// → work 07:00–07:22 (9 km), work → a fast charger 16:22–16:37 (6 km), a DC charge to 80
// %, the charger → home (4 km), an AC charge to 90 % an hour later. The car uploads its
// position at the end of a trip only, and its battery and usage mode every 10 minutes
// while parked: the trips are observed, not reconstructed, and the incremental
// derivation matches a rebuild.
func TestPolestarDay(t *testing.T) {
	t.Parallel()
	st, d, day := playFleet(t, 21*time.Hour, "polestar2.yaml")
	checkPolestarDay(t, st, day)
	checkRebuildOf(t, st, d, "p")
}

func checkPolestarDay(t *testing.T, st *memStore, day time.Time) {
	t.Helper()
	v := st.vehicle("p")
	h := func(hh, mm int) time.Time {
		return day.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
	}
	if len(v.trips) != 3 {
		t.Fatalf("%d trips, want 3: %+v", len(v.trips), v.trips)
	}
	for i, want := range []struct {
		km         float64
		from, to   core.Position
		start, end time.Time
	}{
		{9, psHome, psWork, h(7, 0), h(7, 22)},
		{6, psWork, psCharger, h(16, 22), h(16, 37)},
		{4, psCharger, psHome, h(16, 44), h(16, 54)},
	} {
		tr := v.trips[i]
		if tr.Reconstructed || !slices.Equal(tr.Sources, []string{polestar.Source}) {
			t.Errorf("trip %d: reconstructed %v, sources %v", i, tr.Reconstructed, tr.Sources)
		}
		if !near(tr.DistanceKm, want.km, 0.5) || !at(tr.From, want.from.Lat, want.from.Lon) || !at(tr.To, want.to.Lat, want.to.Lon) {
			t.Errorf("trip %d: %+v km from %+v to %+v", i, tr.DistanceKm, tr.From, tr.To)
		}
		// Parked, the usage mode is read every 10 minutes; driving, every minute.
		if !within(want.start, tr.Start.After, tr.Start.Before) || !within(want.end, tr.End.After, tr.End.Before) ||
			tr.Start.Before.Sub(tr.Start.After) > 10*time.Minute || tr.End.Before.Sub(tr.End.After) > time.Minute {
			t.Errorf("trip %d: start %+v, end %+v; actual %v → %v", i, tr.Start, tr.End, want.start, want.end)
		}
		if !tr.EnergyKWh.OK || tr.Capacity != psNet {
			t.Errorf("trip %d: energy %+v, capacity %+v", i, tr.EnergyKWh, tr.Capacity)
		}
	}

	if len(v.charges) != 2 {
		t.Fatalf("%d charges, want 2: %+v", len(v.charges), v.charges)
	}
	for i, want := range []struct {
		typ      core.ChargeType
		at       core.Position
		start    time.Time
		from, to float64
	}{
		{core.DC, psCharger, h(16, 37), 60, 78},
		{core.AC, psHome, h(17, 54), 79, 90},
	} {
		c := v.charges[i]
		if c.Reconstructed || c.Type != core.Some(want.typ, c.Type.At) || !at(c.Position, want.at.Lat, want.at.Lon) {
			t.Errorf("charge %d: %+v at %+v, reconstructed %v", i, c.Type, c.Position, c.Reconstructed)
		}
		if !within(want.start, c.Start.After, c.Start.Before) || !near(c.StartSoC, want.from, 1) || !near(c.EndSoC, want.to, 1) {
			t.Errorf("charge %d: start %+v, SoC %+v → %+v", i, c.Start, c.StartSoC, c.EndSoC)
		}
		// The energy of the SoC on the variant's net capacity, and of the power read
		// every minute while charging.
		if !near(c.EnergySoCKWh, (want.to-want.from)*0.79, 1) || !c.EnergyPowerKWh.OK || c.Capacity != psNet {
			t.Errorf("charge %d: energy %+v (power %+v), capacity %+v", i, c.EnergySoCKWh, c.EnergyPowerKWh, c.Capacity)
		}
	}
}

// TestFleetOfBothBrands: a Volvo and a Polestar of one account, each read through its
// provider, derive the same events as alone.
func TestFleetOfBothBrands(t *testing.T) {
	t.Parallel()
	st, d, day := playFleet(t, 23*time.Hour+30*time.Minute, "commute.yaml", "polestar2.yaml")
	checkPolestarDay(t, st, day)
	volvo := st.vehicle("v")
	if len(volvo.trips) != 2 || len(volvo.charges) != 1 {
		t.Fatalf("Volvo: %d trips, %d charges; want 2, 1", len(volvo.trips), len(volvo.charges))
	}
	for _, tr := range volvo.trips {
		if !slices.Equal(tr.Sources, []string{"volvo"}) || tr.Capacity != fromCatalog {
			t.Errorf("Volvo trip: sources %v, capacity %+v", tr.Sources, tr.Capacity)
		}
	}
	for _, id := range []string{"v", "p"} {
		for k := range st.vehicle(id).rows {
			if want := map[string]string{"v": "volvo", "p": polestar.Source}[id]; k.Source != want {
				t.Errorf("vehicle %s: a snapshot of %s", id, k.Source)
			}
		}
		checkRebuildOf(t, st, d, id)
	}
}

// TestFleetHealth: the health of both brands, read every rare interval: the Polestar's
// tyres with their pressures, the Volvo's with a warning each, the service and the checks
// of both; the Polestar's pressures over the day.
func TestFleetHealth(t *testing.T) {
	t.Parallel()
	_, d, day := playFleet(t, 12*time.Hour, "commute.yaml", "polestar2.yaml")
	ctx, now := context.Background(), day.Add(12*time.Hour)

	p, err := d.Health(ctx, "a", "p", now)
	if err != nil {
		t.Fatal(err)
	}
	if p.Covers != core.HealthTyres|core.HealthService || !p.Pressures() || p.RecommendedFrontKPa.V != 280 ||
		!p.DaysToService.OK || !p.Service.OK || p.Service.V != core.ServiceOK || len(p.Checks) != 24 ||
		now.Sub(p.CheckedAt) > time.Hour {
		t.Errorf("Polestar: %+v", p)
	}
	v, err := d.Health(ctx, "a", "v", now)
	if err != nil {
		t.Fatal(err)
	}
	if v.Covers != core.HealthTyres|core.HealthService || v.Pressures() || len(v.Tyres) != 4 ||
		v.Tyres[core.RearLeft].Warning.V != core.TyreOK || !v.MonthsToService.OK || !v.DistanceToServiceKm.OK ||
		len(v.Checks) != 27 {
		t.Errorf("Volvo: %+v", v)
	}
	// Before the first pass, nothing is known.
	if h, err := d.Health(ctx, "a", "p", day); err != nil || h.Covers != 0 || !h.CheckedAt.IsZero() {
		t.Errorf("before: %+v, %v", h, err)
	}

	records, err := d.HealthReadings(ctx, "a", "p", day, now, 1000)
	if err != nil {
		t.Fatal(err)
	}
	runs := core.TyreRuns(records, day, now, 90*time.Minute)
	if len(runs) != 1 || len(runs[0]) < 2 {
		t.Fatalf("runs %+v", runs)
	}
	for _, r := range runs[0] {
		if !r.PressureKPa[core.FrontLeft].OK || !r.RecommendedRearKPa.OK {
			t.Errorf("reading %+v", r)
		}
	}
}

func polestarBatteryJSON(soc, rangeKm int, at time.Time) []byte {
	return []byte(`{"data":{"vin":"LPSVSEDE5RL000001","timestamp":{"seconds":"` + strconv.FormatInt(at.Unix(), 10) +
		`"},"batteryChargeLevelPercentage":` + strconv.Itoa(soc) + `,"estimatedDistanceToEmptyKm":` + strconv.Itoa(rangeKm) +
		`,"chargerConnectionStatus":"CHARGER_CONNECTION_STATUS_DISCONNECTED","chargingStatusV2":"CHARGING_STATUS_V2_IDLE"}}`)
}

func polestarAvailabilityJSON(mode string, at time.Time) []byte {
	return []byte(`{"data":{"vin":"LPSVSEDE5RL000001","timestamp":{"seconds":"` + strconv.FormatInt(at.Unix(), 10) +
		`"},"availabilityStatus":"AVAILABILITY_STATUS_AVAILABLE","usageMode":"USAGE_MODE_` + mode + `"}}`)
}

func polestarOdometerJSON(km int, at time.Time) []byte {
	return []byte(`{"data":{"vin":"LPSVSEDE5RL000001","timestamp":{"seconds":"` + strconv.FormatInt(at.Unix(), 10) +
		`"},"odometerMeters":` + strconv.Itoa(km*1000) + `}}`)
}

func polestarLocationJSON(p core.Position, at time.Time) []byte {
	return []byte(`{"data":{"vin":"LPSVSEDE5RL000001","timestamp":{"seconds":"` + strconv.FormatInt(at.Unix(), 10) +
		`"},"coordinate":{"latitude":` + strconv.FormatFloat(p.Lat, 'f', 4, 64) +
		`,"longitude":` + strconv.FormatFloat(p.Lon, 'f', 4, 64) + `}}}`)
}

// TestPolestarLateDrivingStartSoC: on the Polestar Data Portal, the battery is fetched
// before the availability in the same pass. When DRIVING is first seen late in a trip,
// the start SoC must come from the reading measured before the drive started, not from
// the arrival battery fetched milliseconds earlier.
func TestPolestarLateDrivingStartSoC(t *testing.T) {
	t.Parallel()
	st := newMemStore()
	v := st.vehicle("p")
	d := New(st, Sources(volvo.Normalizer{}, polestar.Normalizer{}), core.DefaultParams(), fleetCatalog{}, quiet)
	t0 := time.Date(2026, 12, 11, 6, 45, 0, 0, time.UTC)
	at := t0.Add
	kind := func(ep polestar.Domain) core.Kind { return core.Kind{Source: polestar.Source, Endpoint: string(ep)} }
	put := func(ep polestar.Domain, fetched, checked time.Time, raw []byte) {
		k := kind(ep)
		v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: fetched, CheckedAt: checked, Payload: raw})
	}
	update := func() {
		if err := d.Update(context.Background(), "a", "p"); err != nil {
			t.Fatal(err)
		}
	}

	// Parked at home at 06:45 with 42 %.
	put(polestar.Battery, t0, t0, polestarBatteryJSON(42, 168, t0))
	put(polestar.Availability, t0, t0, polestarAvailabilityJSON("INACTIVE", t0))
	put(polestar.Odometer, t0, t0, polestarOdometerJSON(10000, t0))
	put(polestar.Location, t0, t0, polestarLocationJSON(psHome, t0))
	update()

	// Drive 06:47–08:00 (43 km, 42 % → 33 %); first seen at 07:59 with battery fetched
	// 200 ms before availability.
	late := at(74 * time.Minute)
	put(polestar.Battery, late, late, polestarBatteryJSON(33, 132, late))
	put(polestar.Availability, late.Add(200*time.Millisecond), late.Add(200*time.Millisecond), polestarAvailabilityJSON("DRIVING", at(2*time.Minute)))
	update()

	// Arrived at work at 08:00.
	end := at(75 * time.Minute)
	put(polestar.Availability, end, end, polestarAvailabilityJSON("INACTIVE", end))
	put(polestar.Odometer, end, end, polestarOdometerJSON(10043, end))
	put(polestar.Location, end, end, polestarLocationJSON(psWork, end))
	update()

	if len(v.trips) != 1 {
		t.Fatalf("%d trips, want 1: %+v", len(v.trips), v.trips)
	}
	tr := v.trips[0]
	if tr.Reconstructed || !near(tr.DistanceKm, 43, 0.1) {
		t.Errorf("trip: reconstructed %v, distance %+v", tr.Reconstructed, tr.DistanceKm)
	}
	if !near(tr.StartSoC, 42, 0) || !near(tr.EndSoC, 33, 0) || !near(tr.EnergyKWh, (42-33)*0.79, 0.01) {
		t.Errorf("SoC %+v → %+v, energy %+v; want 42 → 33 (%.2f kWh)", tr.StartSoC, tr.EndSoC, tr.EnergyKWh, (42-33)*0.79)
	}
	checkRebuildOf(t, st, d, "p")
}

// TestPolestarStaleOdometerStartSoC: on the Polestar Data Portal, the odometer can lag
// behind the battery. An unchanged odometer confirmed after the arrival battery arrives
// must not overwrite the reconstructed trip's start SoC with the arrival level.
func TestPolestarStaleOdometerStartSoC(t *testing.T) {
	t.Parallel()
	st := newMemStore()
	v := st.vehicle("p")
	d := New(st, Sources(volvo.Normalizer{}, polestar.Normalizer{}), core.DefaultParams(), fleetCatalog{}, quiet)
	t0 := time.Date(2026, 12, 11, 12, 29, 0, 0, time.UTC)
	at := t0.Add
	kind := func(ep polestar.Domain) core.Kind { return core.Kind{Source: polestar.Source, Endpoint: string(ep)} }
	put := func(ep polestar.Domain, fetched, checked time.Time, raw []byte) {
		k := kind(ep)
		v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: fetched, CheckedAt: checked, Payload: raw})
	}
	update := func() {
		if err := d.Update(context.Background(), "a", "p"); err != nil {
			t.Fatal(err)
		}
	}

	// Parked at 12:29 with 74 %.
	put(polestar.Battery, t0, t0, polestarBatteryJSON(74, 296, t0))
	put(polestar.Odometer, t0, t0, polestarOdometerJSON(10062, t0))
	put(polestar.Location, t0, t0, polestarLocationJSON(psHome, t0))
	update()

	// Unseen 16 km drive ends at 14:28 with 72 %; battery updates at 14:29.
	arrived := at(119 * time.Minute)
	put(polestar.Battery, at(120*time.Minute), at(120*time.Minute), polestarBatteryJSON(72, 288, arrived))
	update()

	// At 14:30 the odometer still returns the 12:29 reading, extending its CheckedAt.
	odoKind := kind(polestar.Odometer)
	v.rows[odoKind][0].CheckedAt = at(121 * time.Minute)
	update()

	// At 14:33 the new odometer (+16 km, stamped at arrival 14:28) arrives.
	put(polestar.Odometer, at(124*time.Minute), at(124*time.Minute), polestarOdometerJSON(10078, arrived))
	put(polestar.Location, at(124*time.Minute), at(124*time.Minute), polestarLocationJSON(psWork, arrived))
	update()

	if len(v.trips) != 1 {
		t.Fatalf("%d trips, want 1: %+v", len(v.trips), v.trips)
	}
	tr := v.trips[0]
	if !tr.Reconstructed || !near(tr.DistanceKm, 16, 0.1) {
		t.Errorf("trip: reconstructed %v, distance %+v", tr.Reconstructed, tr.DistanceKm)
	}
	if !near(tr.StartSoC, 74, 0) || !near(tr.EndSoC, 72, 0) || !near(tr.EnergyKWh, (74-72)*0.79, 0.01) {
		t.Errorf("SoC %+v → %+v, energy %+v; want 74 → 72 (%.2f kWh)", tr.StartSoC, tr.EndSoC, tr.EnergyKWh, (74-72)*0.79)
	}
	checkRebuildOf(t, st, d, "p")
}

// TestPolestarFrozenOdometer: the portal returns the car's last upload, and the car may
// drive without uploading. Read again at 14:30, the odometer the car recorded at 12:30
// tells nothing of where it was then: it drove from 14:00, and uploaded the new odometer
// at 14:33. The reconstructed trip starts after 12:30, at the level the car measured
// before it, not after the 14:30 read, which would give it the arrival's level.
func TestPolestarFrozenOdometer(t *testing.T) {
	t.Parallel()
	st := newMemStore()
	v := st.vehicle("p")
	d := New(st, Sources(volvo.Normalizer{}, polestar.Normalizer{}), core.DefaultParams(), fleetCatalog{}, quiet)
	t0 := time.Date(2026, 12, 11, 11, 30, 0, 0, time.UTC) // 12:30 in Paris
	at := t0.Add
	kind := func(ep polestar.Domain) core.Kind { return core.Kind{Source: polestar.Source, Endpoint: string(ep)} }
	put := func(ep polestar.Domain, fetched, checked time.Time, raw []byte) {
		k := kind(ep)
		v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: fetched, CheckedAt: checked, Payload: raw})
	}
	update := func() {
		if err := d.Update(context.Background(), "a", "p"); err != nil {
			t.Fatal(err)
		}
	}

	// Read hourly. Parked at 12:30: 74 % measured at 12:26, the odometer recorded at 12:30.
	put(polestar.Battery, at(time.Hour), at(time.Hour), polestarBatteryJSON(74, 296, at(-4*time.Minute)))
	put(polestar.Odometer, at(time.Hour), at(2*time.Hour), polestarOdometerJSON(10062, t0))
	put(polestar.Location, at(time.Hour), at(time.Hour), polestarLocationJSON(psHome, t0))
	update()

	// At 14:30, mid-drive, the battery measured at 14:28; the odometer read again unchanged.
	put(polestar.Battery, at(2*time.Hour), at(2*time.Hour), polestarBatteryJSON(72, 288, at(118*time.Minute)))
	update()

	// At 15:30, the odometer the car uploaded as it arrived at 14:33 (+15 km).
	arrived := at(123 * time.Minute)
	put(polestar.Odometer, at(3*time.Hour), at(3*time.Hour), polestarOdometerJSON(10077, arrived))
	put(polestar.Location, at(3*time.Hour), at(3*time.Hour), polestarLocationJSON(psWork, arrived))
	put(polestar.Battery, at(3*time.Hour), at(3*time.Hour), polestarBatteryJSON(72, 288, at(118*time.Minute)))
	update()

	if len(v.trips) != 1 {
		t.Fatalf("%d trips, want 1: %+v", len(v.trips), v.trips)
	}
	tr := v.trips[0]
	if !tr.Reconstructed || !tr.Start.After.Equal(t0) {
		t.Errorf("trip: reconstructed %v, started after %v, want after %v", tr.Reconstructed, tr.Start.After, t0)
	}
	if !near(tr.StartSoC, 74, 0) || !near(tr.EndSoC, 72, 0) {
		t.Errorf("SoC %+v → %+v, want 74 → 72", tr.StartSoC, tr.EndSoC)
	}
	checkRebuildOf(t, st, d, "p")
}

// polestarChargingJSON is a battery reading of a car charging on AC.
func polestarChargingJSON(soc, rangeKm int, at time.Time) []byte {
	return []byte(`{"data":{"vin":"LPSVSEDE5RL000001","timestamp":{"seconds":"` + strconv.FormatInt(at.Unix(), 10) +
		`"},"batteryChargeLevelPercentage":` + strconv.Itoa(soc) + `,"estimatedDistanceToEmptyKm":` + strconv.Itoa(rangeKm) +
		`,"chargerConnectionStatus":"CHARGER_CONNECTION_STATUS_CONNECTED","chargingStatusV2":"CHARGING_STATUS_V2_CHARGING","chargingPowerWatts":7400}}`)
}

// TestPolestarFrozenOdometerAfterCharge: the odometer the car recorded as it parked is
// read again all day, while it charged. The drive the next odometer reveals may have
// been before the charge (to a charger) or after it: it starts after the odometer the
// car recorded, without a start level, never at the level from before the charge.
func TestPolestarFrozenOdometerAfterCharge(t *testing.T) {
	t.Parallel()
	st := newMemStore()
	v := st.vehicle("p")
	d := New(st, Sources(volvo.Normalizer{}, polestar.Normalizer{}), core.DefaultParams(), fleetCatalog{}, quiet)
	t0 := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return t0.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	kind := func(ep polestar.Domain) core.Kind { return core.Kind{Source: polestar.Source, Endpoint: string(ep)} }
	put := func(ep polestar.Domain, fetched, checked time.Time, raw []byte) {
		k := kind(ep)
		v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: fetched, CheckedAt: checked, Payload: raw})
	}
	update := func() {
		if err := d.Update(context.Background(), "a", "p"); err != nil {
			t.Fatal(err)
		}
	}

	// Parked at 08:00 with 40 %; the odometer read again unchanged until 17:00.
	put(polestar.Battery, at(0, 0), at(0, 50), polestarBatteryJSON(40, 160, at(0, 0)))
	put(polestar.Odometer, at(0, 0), at(9, 0), polestarOdometerJSON(10000, at(0, 0)))
	put(polestar.Location, at(0, 0), at(0, 0), polestarLocationJSON(psHome, at(0, 0)))
	update()
	// Charging from 09:00 to 12:00, 40 % → 80 %.
	for h := 1; h <= 4; h++ {
		put(polestar.Battery, at(h, 0), at(h, 0), polestarChargingJSON(40+(h-1)*13, 160+(h-1)*52, at(h, 0)))
		update()
	}
	put(polestar.Battery, at(4, 10), at(9, 0), polestarBatteryJSON(80, 320, at(4, 5)))
	update()
	// A drive at 17:00 the portal never saw, revealed by the odometer at 18:00.
	put(polestar.Battery, at(10, 0), at(10, 0), polestarBatteryJSON(75, 300, at(9, 35)))
	put(polestar.Odometer, at(10, 0), at(10, 0), polestarOdometerJSON(10030, at(9, 35)))
	put(polestar.Location, at(10, 0), at(10, 0), polestarLocationJSON(psWork, at(9, 35)))
	update()
	put(polestar.Battery, at(11, 0), at(11, 0), polestarBatteryJSON(75, 300, at(9, 35)))
	update()

	if len(v.trips) != 1 {
		t.Fatalf("%d trips, want 1: %+v", len(v.trips), v.trips)
	}
	tr := v.trips[0]
	if !tr.Start.After.Equal(at(0, 0)) || tr.StartSoC.OK || tr.EnergyKWh.OK || !near(tr.EndSoC, 75, 0) {
		t.Errorf("trip started after %v, SoC %+v → %+v, energy %+v; want after 08:00, no start level nor energy, → 75",
			tr.Start.After, tr.StartSoC, tr.EndSoC, tr.EnergyKWh)
	}
	checkRebuildOf(t, st, d, "p")
}

// The battery upload after the drive already shows the car charging. Availability
// and battery are fetched separately, in either order.
func TestPolestarPluggedOnArrival(t *testing.T) {
	t.Parallel()
	for _, minute := range []int{69, 73} {
		t.Run(strconv.Itoa(minute), func(t *testing.T) {
			st := newMemStore()
			v := st.vehicle("p")
			d := New(st, Sources(volvo.Normalizer{}, polestar.Normalizer{}), core.DefaultParams(), fleetCatalog{}, quiet)
			at := func(min int) time.Time { return time.Date(2026, 12, 16, 6, 40+min, 0, 0, time.UTC) }
			put := func(ep polestar.Domain, min int, raw []byte) {
				k := core.Kind{Source: polestar.Source, Endpoint: string(ep)}
				v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: at(min), CheckedAt: at(min), Payload: raw})
			}
			update := func() {
				t.Helper()
				if err := d.Update(context.Background(), "a", "p"); err != nil {
					t.Fatal(err)
				}
			}
			put(polestar.Battery, 0, polestarBatteryJSON(47, 188, at(0)))
			put(polestar.Odometer, 0, polestarOdometerJSON(10000, at(0)))
			put(polestar.Availability, 0, polestarAvailabilityJSON("INACTIVE", at(0)))
			put(polestar.Availability, 5, polestarAvailabilityJSON("DRIVING", at(5)))
			update()
			if minute < 70 {
				put(polestar.Battery, minute, polestarChargingJSON(38, 152, at(68)))
				update()
			}
			put(polestar.Availability, 70, polestarAvailabilityJSON("INACTIVE", at(67)))
			put(polestar.Odometer, 70, polestarOdometerJSON(10037, at(67)))
			update()
			if minute > 70 {
				put(polestar.Battery, minute, polestarChargingJSON(38, 152, at(68)))
			}
			put(polestar.Battery, 75, polestarChargingJSON(40, 160, at(75)))
			put(polestar.Battery, 320, polestarBatteryJSON(90, 360, at(320)))
			update()
			if len(v.trips) != 1 || len(v.charges) != 1 {
				t.Fatalf("trips %+v, charges %+v", v.trips, v.charges)
			}
			tr, ch := v.trips[0], v.charges[0]
			if tr.Reconstructed || !near(tr.StartSoC, 47, 0) || !near(tr.EndSoC, 38, 0) ||
				!near(tr.EndRangeKm, 152, 0) || !near(tr.EnergyKWh, 7.11, 0.01) || !near(ch.StartSoC, 38, 0) {
				t.Errorf("trip %+v, charge start %+v", tr, ch.StartSoC)
			}
			checkRebuildOf(t, st, d, "p")
		})
	}
}
