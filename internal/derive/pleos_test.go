package derive

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"runsten/internal/collector"
	"runsten/internal/collector/pleossource"
	"runsten/internal/core"
	"runsten/internal/platform/clock"
	"runsten/internal/pleos"
	"runsten/internal/simulator/pleosapi"
	"runsten/internal/simulator/scenario"
	"runsten/internal/simulator/vehicle"
	"runsten/internal/simulator/volvoapi"
	"runsten/internal/volvo"
)

// playPleos runs the collector against a scenario of the repository on the simulated
// Pleos Vehicle Data API, under one account: the car of brand kia, read with the
// simulator's key. The events are derived incrementally after each pass, until the
// given time past the scenario's start day.
func playPleos(t *testing.T, until time.Duration, file string) (*memStore, *Deriver, time.Time) {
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
	t0 := sim.StatusAt(sc.Start).Now
	target := collector.Target{
		AccountID: "a", VehicleID: "k", VIN: sim.VIN(), ConnectionID: "kc",
		Provider: pleos.Kia.Provider(), CredentialSetAt: t0,
	}
	clk := clock.NewManual(t0)
	mux := http.NewServeMux()
	mux.Handle(pleosapi.Prefix, pleosapi.NewHandler([]pleosapi.Source{sim}, clk,
		pleosapi.DevCredential(), pleosapi.DefaultBehavior()))
	mux.Handle("/", volvoapi.NewHandler(nil, clk, volvoapi.DefaultLimits(), volvoapi.Faults{}, volvoapi.DefaultOAuth()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	st := newMemStore(target)
	d := New(st, Sources(volvo.Normalizer{}, pleos.Normalizer{}), core.DefaultParams(), pleosCatalog{}, quiet)
	c := collector.New(volvo.NewClient(srv.URL, "key", srv.Client()), st, fixedToken{}, clk, collector.DefaultIntervals(),
		collector.DefaultQuota(), quiet, nil, d)
	dev := pleosapi.DevCredential()
	c.AddSource(pleossource.New(pleos.NewClient(srv.URL+pleosapi.Prefix, srv.Client()),
		func(context.Context, string, string) (pleossource.Credential, error) {
			return pleossource.Credential{ClientID: dev.ClientID, ClientSecret: dev.ClientSecret, Brand: pleos.Kia}, nil
		}, clk), st)
	day := t0.Truncate(24 * time.Hour)
	for clk.Now().Before(day.Add(until)) {
		if err := c.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		clk.Advance(15 * time.Second)
	}
	return st, d, day
}

// pleosCatalog knows the demonstration EV6, as the catalog knows the variant its user
// chose: 74 kWh, the usable capacity of ev6.yaml.
type pleosCatalog struct{}

func (pleosCatalog) NetCapacity(context.Context, string, string) (core.NetCapacity, error) {
	return func(n core.Snapshot) (float64, bool) {
		return 74, n.Family.V == "EV6"
	}, nil
}

// Where the demonstration EV6 goes, and the net capacity its derivation rests on.
var (
	pleosHome = core.Position{Lat: 45.7640, Lon: 4.8357}
	pleosWork = core.Position{Lat: 45.7980, Lon: 4.8300}
)

// TestPleosDay: the demonstration EV6's day, read through the Pleos Vehicle Data API:
// home → work in the morning, work → home in the evening, an AC charge at home after.
// The car sends at each change and every five minutes driving or charging, the API
// returns its last send and the collector reads it at its own cadence, dated from the
// car's own clock: the trips are observed, and the incremental derivation matches a
// rebuild (the rule of TestIncrementalMatchesRebuild).
func TestPleosDay(t *testing.T) {
	t.Parallel()
	st, d, day := playPleos(t, 27*time.Hour, "ev6.yaml")
	v := st.vehicle("k")
	if len(v.trips) != 2 {
		t.Fatalf("%d trips derived, want the two drives of the day:\n%+v", len(v.trips), v.trips)
	}
	// The drives of the scenario: 07:00 to work, 16:20 back.
	for i, want := range []struct {
		from, to core.Position
		start    time.Duration
	}{{pleosHome, pleosWork, 7 * time.Hour}, {pleosWork, pleosHome, 16*time.Hour + 20*time.Minute}} {
		trip := v.trips[i]
		if !near(trip.DistanceKm, 8, 0.5) || !at(trip.From, want.from.Lat, want.from.Lon) ||
			!at(trip.To, want.to.Lat, want.to.Lon) {
			t.Errorf("the drive %d: %+v", i+1, trip)
		}
		if !within(trip.Start.After, day.Add(want.start-30*time.Minute), day.Add(want.start+30*time.Minute)) {
			t.Errorf("the drive %d starts after %v, want about %v", i+1, trip.Start.After, day.Add(want.start))
		}
	}
	if len(v.charges) != 1 {
		t.Fatalf("%d charges derived, want the AC charge of the evening:\n%+v", len(v.charges), v.charges)
	}
	charge := v.charges[0]
	if !near(charge.StartSoC, 60, 6) || !near(charge.EndSoC, 90, 1) {
		t.Errorf("the charge: %+v", charge)
	}
	if !charge.Type.OK || charge.Type.V != core.AC {
		t.Errorf("the charge's type: %+v", charge.Type)
	}
	// The API gives no charging power: the charge keeps the energy of its state of
	// charge alone, over the net capacity of the catalog (74 kWh).
	if !near(charge.EnergySoCKWh, 0.30*74, 3) {
		t.Errorf("the charge's energy: %+v", charge.EnergySoCKWh)
	}
	if charge.EnergyPowerKWh.OK {
		t.Errorf("the charge's power energy: %+v", charge.EnergyPowerKWh)
	}
	// The API returns the car's last send, which it keeps returning while the car drives
	// without sending: each reading of the series is the source's, which may freeze.
	readings, err := d.Readings(context.Background(), "a", "k", day, day.Add(27*time.Hour), 10_000)
	if err != nil || len(readings) == 0 {
		t.Fatalf("%d readings, %v", len(readings), err)
	}
	for i, r := range readings {
		if !r.MayFreeze {
			t.Errorf("reading %d, fetched at %v: not told its source may freeze", i, r.FetchedAt)
		}
	}
	checkRebuildOf(t, st, d, "k")
}

// TestPleosReservedCharging: a charge a schedule started, which the car tells as
// reservedCharging for the whole of it, charge.charging true, then invalid once it is
// over. Read every ten minutes, some responses read again unchanged before the car sent
// anew: one observed AC charge from the first active reading to the idle one, not
// pieces rebuilt from the state of charge, and none in progress after it. The
// incremental derivation matches a rebuild.
func TestPleosReservedCharging(t *testing.T) {
	t.Parallel()
	st := newMemStore()
	v := st.vehicle("k")
	d := New(st, Sources(volvo.Normalizer{}, pleos.Normalizer{}), core.DefaultParams(), pleosCatalog{}, quiet)
	k := core.Kind{Source: pleos.Source, Endpoint: string(pleos.Batteries)}
	t0 := time.Date(2026, 11, 17, 13, 0, 0, 0, time.UTC)
	reading := func(status string, charging bool, soc float64, at time.Time) []byte {
		return fmt.Appendf(nil, `{"data":{"charge":{"plugin":"connected","status":%q,"charging":%t,`+
			`"remainTime":0,"stateOfCharge":%.1f,"targetStateOfCharge":{"quick":80,"standard":80}},`+
			`"timestamp":%q},"meta":{"code":200,"success":true}}`, status, charging, soc, at.Format(time.RFC3339))
	}
	step := 10 * time.Minute
	add := func(i int, status string, charging bool, soc float64, again bool) {
		at := t0.Add(time.Duration(i) * step)
		checked := at
		if again {
			checked = at.Add(step) // the same response read again before the car sent anew
		}
		v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: at, CheckedAt: checked, Payload: reading(status, charging, soc, at)})
		if err := d.Update(context.Background(), "a", "k"); err != nil {
			t.Fatal(err)
		}
	}
	add(0, "reservedCharging", false, 17, false) // plugged in, the schedule waits
	soc, i := 17.0, 1
	for ; soc < 40; i++ {
		soc += 1.5
		add(i, "reservedCharging", true, soc, i%3 == 0)
		if i%3 == 0 {
			i++
		}
	}
	add(i, "invalid", false, soc, false)
	add(i+1, "invalid", false, soc, false)

	if len(v.charges) != 1 {
		t.Fatalf("%d charges derived, want one:\n%+v", len(v.charges), v.charges)
	}
	c := v.charges[0]
	if c.Reconstructed || !c.Type.OK || c.Type.V != core.AC {
		t.Errorf("the charge, observed and AC: %+v", c)
	}
	if !near(c.StartSoC, 17, 0) || !near(c.EndSoC, soc, 0) {
		t.Errorf("the charge's SoC: %v → %v, want 17 → %v", c.StartSoC, c.EndSoC, soc)
	}
	open, err := d.InProgress(context.Background(), "a", "k", nil)
	if err != nil {
		t.Fatal(err)
	}
	if open.OK {
		t.Errorf("a charge in progress after the idle reading: %+v", open.V)
	}
	checkRebuildOf(t, st, d, "k")
}

// A car can send the odometer and position together after parking, even though
// the collector reads the two endpoints almost an hour apart.
func TestPleosLateArrival(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	record := func(ep pleos.Endpoint, read, sent time.Duration, fields string) core.Record {
		raw := fmt.Sprintf(`{"data":{"timestamp":%q,%s}}`, start.Add(sent).Format(time.RFC3339), fields)
		s, err := pleos.Normalize(ep, []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		at := start.Add(read)
		return core.Record{Source: pleos.Source, Snapshot: s, FetchedAt: at, CheckedAt: at, MayFreeze: true}
	}
	drive := func(read, sent time.Duration, km int) core.Record {
		return record(pleos.Driving, read, sent, fmt.Sprintf(`"ignition":{"status":"off"},"odometer":{"unit":"km","value":%d}`, km))
	}
	const day = 24 * time.Hour
	const location = `"location":{"type":0,"latitude":45,"longitude":4}`
	base := []core.Record{
		drive(0, 0, 100), drive(day+time.Minute, day, 108),
		record(pleos.Batteries, day+20*time.Minute, day, `"charge":{"stateOfCharge":50}`),
		drive(day+30*time.Minute, day, 108),
	}
	for _, tc := range []struct {
		name string
		sent time.Duration
		km   int
		want bool
	}{
		{"same send", day, 108, true},
		{"later send", day + time.Minute, 108, true},
		{"stale", day - time.Minute, 108, false},
		{"moved again", day, 112, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append(slices.Clone(base), drive(day+40*time.Minute, day+35*time.Minute, tc.km))
			p := core.DefaultParams()
			before := core.Derive(rows, core.Cursor{}, p, nil)
			rows = append(rows, record(pleos.Locations, day+time.Hour, tc.sent, location))
			got := core.Derive(rows, core.Cursor{}, p, nil)
			if len(got.Trips) == 0 || !got.Trips[0].Reconstructed || !got.Trips[0].Start.After.Equal(start) || got.Trips[0].To.OK != tc.want {
				t.Fatalf("unexpected trips: %+v", got.Trips)
			}
			if tc.want {
				replay := core.Derive(rows, before.Cursor, p, nil)
				if len(replay.Trips) != 1 || replay.Trips[0].To != got.Trips[0].To {
					t.Fatalf("incremental arrival: %+v", replay.Trips)
				}
				p.VehicleTimestamps = false
				if core.Derive(rows, core.Cursor{}, p, nil).Trips[0].To.OK {
					t.Fatal("late position accepted without trusted timestamps")
				}
			}
		})
	}
	// An upload outside the trip bounds cannot establish an arrival.
	for _, stamp := range []time.Duration{-time.Minute, day + 2*time.Minute} {
		rows := slices.Clone(base)
		rows[1] = drive(day+time.Minute, stamp, 108)
		rows = append(rows, record(pleos.Locations, day+time.Hour, stamp+30*time.Second, location))
		got := core.Derive(rows, core.Cursor{}, core.DefaultParams(), nil)
		if len(got.Trips) != 1 || got.Trips[0].To.OK {
			t.Fatalf("accepted invalid odometer stamp %v: %+v", stamp, got.Trips)
		}
	}
	// A later drive rules out the position even when both endpoints were
	// read in one pass, in either order, or in one combined record.
	next := drive(day+time.Hour, day+time.Hour, 112)
	pos := record(pleos.Locations, day+time.Hour, day+time.Hour, location)
	both := next
	both.Snapshot.Covers |= core.FieldPosition
	both.Snapshot.Position = pos.Snapshot.Position
	for _, group := range [][]core.Record{{next, pos}, {pos, next}, {both}} {
		got := core.Derive(append(slices.Clone(base), group...), core.Cursor{}, core.DefaultParams(), nil)
		if len(got.Trips) != 2 || got.Trips[0].To.OK || !got.Trips[1].To.OK {
			t.Fatalf("position belongs to the second trip: %+v", got.Trips)
		}
	}
}
