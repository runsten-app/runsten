package derive

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"runsten/internal/collector"
	"runsten/internal/collector/fordsource"
	"runsten/internal/core"
	"runsten/internal/ford"
	"runsten/internal/platform/clock"
	"runsten/internal/simulator/fordapi"
	"runsten/internal/simulator/scenario"
	"runsten/internal/simulator/vehicle"
	"runsten/internal/simulator/volvoapi"
	"runsten/internal/volvo"
)

// fordCalls records when the simulated FordConnect Query was read, and counts its 429s.
type fordCalls struct {
	mu          sync.Mutex
	clk         clock.Clock
	reads       []time.Time
	garages     []time.Time // those of the garage
	telemetries []time.Time // those of the telemetry
	limited     int
	next        http.Handler
}

func (c *fordCalls) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rec := &statusRecorder{ResponseWriter: w}
	c.next.ServeHTTP(rec, r)
	if r.Method != http.MethodGet {
		return // the token endpoint: not a read
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads = append(c.reads, c.clk.Now())
	if strings.HasSuffix(r.URL.Path, "/garage") {
		c.garages = append(c.garages, c.clk.Now())
	} else {
		c.telemetries = append(c.telemetries, c.clk.Now())
	}
	if rec.status == http.StatusTooManyRequests {
		c.limited++
	}
}

// fordGrant keeps the connection's credential, as the store does.
type fordGrant struct {
	mu   sync.Mutex
	cred fordsource.Credential
}

func (g *fordGrant) FordCredential(context.Context, string, string) (fordsource.Credential, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cred, nil
}

func (g *fordGrant) RotateFordToken(_ context.Context, _, _ string, _ time.Time, token string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cred.Refresh = token
	return nil
}

func (*fordGrant) SetCredentialExpiry(context.Context, string, string, time.Time, time.Time) error {
	return nil
}

// playFord runs the collector against a scenario of the repository on the simulated
// FordConnect Query, under one account, signed in with the simulator's application. The
// events are derived incrementally after each pass, until the given time past the
// scenario's start day.
func playFord(t *testing.T, until time.Duration, file string) (*memStore, *Deriver, time.Time, *fordCalls) {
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
		AccountID: "a", VehicleID: "f", VIN: sim.VIN(), ConnectionID: "fc", Provider: ford.Source, CredentialSetAt: t0.Add(-time.Hour),
	}
	clk := clock.NewManual(t0)
	calls := &fordCalls{
		clk:  clk,
		next: fordapi.NewHandler([]fordapi.Source{sim}, clk, fordapi.DevApplication(), fordapi.DefaultBehavior()),
	}
	mux := http.NewServeMux()
	mux.Handle(fordapi.Prefix, calls)
	mux.Handle("/", volvoapi.NewHandler(nil, clk, volvoapi.DefaultLimits(), volvoapi.Faults{}, volvoapi.DefaultOAuth()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := ford.NewClient(ford.Hosts{
		Auth: srv.URL + fordapi.Prefix + "auth/init", Token: srv.URL + fordapi.Prefix + "token", API: srv.URL + "/ford",
	}, srv.Client())
	dev := fordapi.DevApplication()
	app := ford.Application{ClientID: dev.ClientID, ClientSecret: dev.ClientSecret, RedirectURI: "http://localhost/auth/ford/callback"}
	authURL, err := client.AuthorizationURL(app, "state")
	if err != nil {
		t.Fatal(err)
	}
	hc := *srv.Client()
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, authURL, http.NoBody)
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	back, _ := url.Parse(resp.Header.Get("Location"))
	tok, err := client.Exchange(t.Context(), app, back.Query().Get("code"))
	if err != nil {
		t.Fatal(err)
	}
	calls.mu.Lock()
	calls.reads, calls.garages, calls.telemetries = nil, nil, nil // the sign-in's own request
	calls.mu.Unlock()

	st := newMemStore(target)
	d := New(st, Sources(volvo.Normalizer{}, ford.Normalizer{}), core.DefaultParams(), fordCatalog{}, quiet)
	c := collector.New(volvo.NewClient(srv.URL, "key", srv.Client()), st, fixedToken{}, clk, collector.DefaultIntervals(),
		collector.DefaultQuota(), quiet, nil, d)
	c.AddSource(fordsource.New(client, &fordGrant{cred: fordsource.Credential{Application: app, Refresh: tok.Refresh, SetAt: t0.Add(-time.Hour)}}, clk), st)
	day := t0.Truncate(24 * time.Hour)
	for clk.Now().Before(day.Add(until)) {
		if err := c.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		clk.Advance(15 * time.Second)
	}
	return st, d, day, calls
}

// fordCatalog knows the demonstration Puma, as the catalog knows the variant its user
// chose: 43 kWh, the usable capacity of puma.yaml.
type fordCatalog struct{}

func (fordCatalog) NetCapacity(context.Context, string, string) (core.NetCapacity, error) {
	return func(n core.Snapshot) (float64, bool) {
		return 43, n.Family.V == "Puma Gen-E"
	}, nil
}

// TestFordDays: the demonstration Puma's two days, read through FordConnect Query: home →
// work and back, an AC charge at home, then a trip to the mountain with a DC charge on
// the way. The ignition tells each drive, read every minute then; the charges have their
// power, from the charger's voltage and current. No call is answered 429, two reads of
// one endpoint are never within Ford's 30 seconds, and the incremental derivation matches
// a rebuild.
func TestFordDays(t *testing.T) {
	t.Parallel()
	st, d, day, calls := playFord(t, 36*time.Hour, "puma.yaml")
	v := st.vehicle("f")
	if calls.limited > 0 {
		t.Errorf("%d calls answered 429", calls.limited)
	}
	for _, reads := range [][]time.Time{calls.telemetries, calls.garages} {
		for i := 1; i < len(reads); i++ {
			if gap := reads[i].Sub(reads[i-1]); gap < 30*time.Second {
				t.Errorf("two reads of an endpoint %v apart, at %v", gap, reads[i])
			}
		}
	}
	// The garage, due with the telemetry at the first pass, is read in the same pass, the
	// limit being per endpoint, then daily.
	if len(calls.garages) != 2 || !calls.garages[0].Equal(calls.reads[0]) {
		t.Errorf("the garage read at %v, the first telemetry at %v", calls.garages, calls.reads[0])
	}
	// A read every 5 minutes parked and every minute driving or charging, over 36 hours.
	if n := len(calls.reads); n > 1100 {
		t.Errorf("%d calls in 36 hours", n)
	}
	home, work := core.Position{Lat: 45.7640, Lon: 4.8357}, core.Position{Lat: 45.7980, Lon: 4.8300}
	if len(v.trips) != 4 {
		t.Fatalf("%d trips derived, want the four drives:\n%+v", len(v.trips), v.trips)
	}
	for i, want := range []struct {
		from, to core.Position
		start    time.Duration
	}{{home, work, 7 * time.Hour}, {work, home, 16*time.Hour + 25*time.Minute}} {
		trip := v.trips[i]
		// The odometer comes in whole kilometres.
		if !near(trip.DistanceKm, 8, 1.5) || !at(trip.From, want.from.Lat, want.from.Lon) || !at(trip.To, want.to.Lat, want.to.Lon) {
			t.Errorf("the drive %d: %+v", i+1, trip)
		}
		if !within(trip.Start.After, day.Add(want.start-10*time.Minute), day.Add(want.start+10*time.Minute)) {
			t.Errorf("the drive %d starts after %v, want about %v", i+1, trip.Start.After, day.Add(want.start))
		}
	}
	if len(v.charges) != 2 {
		t.Fatalf("%d charges derived, want the AC charge at home and the DC one on the way:\n%+v", len(v.charges), v.charges)
	}
	ac, dc := v.charges[0], v.charges[1]
	if !ac.Type.OK || ac.Type.V != core.AC || !near(ac.EndSoC, 90, 1) {
		t.Errorf("the AC charge: %+v", ac)
	}
	// Read every minute, a fast charge's end may be seen a few percent short: the car
	// leaves before the next read.
	if !dc.Type.OK || dc.Type.V != core.DC || !near(dc.EndSoC, 80, 4) {
		t.Errorf("the DC charge: %+v", dc)
	}
	if !ac.EnergyPowerKWh.OK || !dc.EnergyPowerKWh.OK {
		t.Errorf("the charges' power energies: %+v, %+v", ac.EnergyPowerKWh, dc.EnergyPowerKWh)
	}
	if trip := v.trips[2]; !near(trip.DistanceKm, 110, 1.5) {
		t.Errorf("the drive to the charger: %+v", trip)
	}
	if trip := v.trips[3]; !near(trip.DistanceKm, 60, 1.5) {
		t.Errorf("the drive to the mountain: %+v", trip)
	}
	checkRebuildOf(t, st, d, "f")
}

// TestFordPartialTelemetryStartSoC: Ford serves every telemetry metric from one endpoint
// and may omit metrics in a response. Partial updates must retain the baseline SoC row
// across cursor settlement and keep a historical paired range when a repeated SoC arrives
// without range, matching a full rebuild.
func TestFordPartialTelemetryStartSoC(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)
	at := t0.Add
	ts := func(d time.Duration) string { return at(d).Format(time.RFC3339) }
	k := core.Kind{Source: ford.Source, Endpoint: string(ford.Telemetry)}
	gk := core.Kind{Source: ford.Source, Endpoint: string(ford.Garage)}
	garage := `{"vehicles":[{"vin":"WF0PXXGCHPRL00001","modelName":"Puma Gen-E","modelYear":"2026"}]}`

	type step struct {
		at      time.Duration
		payload string
	}
	tests := []struct {
		name       string
		steps      []step
		startSoC   float64
		startRange float64
		endSoC     float64
	}{
		{
			name: "odometer-only response retains baseline SoC across cursor settle",
			steps: []step{
				{0, `{"metrics":{` +
					`"ignitionStatus":{"value":"OFF","updateTime":"` + ts(0) + `"},` +
					`"odometer":{"value":1000,"updateTime":"` + ts(0) + `"},` +
					`"xevBatteryStateOfCharge":{"value":42,"updateTime":"` + ts(0) + `"},` +
					`"xevBatteryRange":{"value":168,"updateTime":"` + ts(0) + `"},` +
					`"position":{"value":{"location":{"lat":45.7640,"lon":4.8357},"gpsDimension":"3D"},"updateTime":"` + ts(0) + `"}}}`},
				// Partial odometer-only response (< MinTripKm, SoC omitted).
				{10 * time.Minute, `{"metrics":{"odometer":{"value":1000.5,"updateTime":"` + ts(10*time.Minute) + `"}}}`},
				// Battery drops to 33 % @ 80; cursor settles on the earlier row.
				{80 * time.Minute, `{"metrics":{"xevBatteryStateOfCharge":{"value":33,"updateTime":"` + ts(80*time.Minute) + `"},"xevBatteryRange":{"value":132,"updateTime":"` + ts(80*time.Minute) + `"}}}`},
				// Delayed ignition ON stamped minute 15 (within [10, 90]).
				{90 * time.Minute, `{"metrics":{"ignitionStatus":{"value":"ON","updateTime":"` + ts(15*time.Minute) + `"}}}`},
				{95 * time.Minute, `{"metrics":{` +
					`"ignitionStatus":{"value":"OFF","updateTime":"` + ts(95*time.Minute) + `"},` +
					`"odometer":{"value":1043,"updateTime":"` + ts(95*time.Minute) + `"},` +
					`"position":{"value":{"location":{"lat":45.7980,"lon":4.8300},"gpsDimension":"3D"},"updateTime":"` + ts(95*time.Minute) + `"}}}`},
			},
			startSoC:   42,
			startRange: 168,
			endSoC:     33,
		},
		{
			name: "repeated SoC without range keeps historical paired range",
			steps: []step{
				{0, `{"metrics":{` +
					`"ignitionStatus":{"value":"OFF","updateTime":"` + ts(0) + `"},` +
					`"odometer":{"value":1000,"updateTime":"` + ts(0) + `"},` +
					`"position":{"value":{"location":{"lat":45.7640,"lon":4.8357},"gpsDimension":"3D"},"updateTime":"` + ts(0) + `"}}}`},
				{5 * time.Minute, `{"metrics":{"xevBatteryStateOfCharge":{"value":42,"updateTime":"` + ts(5*time.Minute) + `"},"xevBatteryRange":{"value":168,"updateTime":"` + ts(5*time.Minute) + `"}}}`},
				{80 * time.Minute, `{"metrics":{"xevBatteryStateOfCharge":{"value":41,"updateTime":"` + ts(80*time.Minute) + `"},"xevBatteryRange":{"value":164,"updateTime":"` + ts(80*time.Minute) + `"}}}`},
				// Combined record repeats SoC 42@5 without range alongside Engine ON@15.
				{90 * time.Minute, `{"metrics":{"ignitionStatus":{"value":"ON","updateTime":"` + ts(15*time.Minute) + `"},"xevBatteryStateOfCharge":{"value":42,"updateTime":"` + ts(5*time.Minute) + `"}}}`},
				{95 * time.Minute, `{"metrics":{` +
					`"ignitionStatus":{"value":"OFF","updateTime":"` + ts(95*time.Minute) + `"},` +
					`"odometer":{"value":1020,"updateTime":"` + ts(95*time.Minute) + `"},` +
					`"position":{"value":{"location":{"lat":45.7980,"lon":4.8300},"gpsDimension":"3D"},"updateTime":"` + ts(95*time.Minute) + `"}}}`},
			},
			startSoC:   42,
			startRange: 168,
			endSoC:     41,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := newMemStore()
			v := st.vehicle("f")
			d := New(st, Sources(volvo.Normalizer{}, ford.Normalizer{}), core.DefaultParams(), fordCatalog{}, quiet)
			v.rows[gk] = append(v.rows[gk], Snapshot{Kind: gk, FetchedAt: t0, CheckedAt: t0, Payload: []byte(garage)})
			for _, s := range tt.steps {
				fetched := at(s.at)
				v.rows[k] = append(v.rows[k], Snapshot{Kind: k, FetchedAt: fetched, CheckedAt: fetched, Payload: []byte(s.payload)})
				if err := d.Update(context.Background(), "a", "f"); err != nil {
					t.Fatal(err)
				}
			}
			if len(v.trips) != 1 {
				t.Fatalf("%d trips, want 1: %+v", len(v.trips), v.trips)
			}
			tr := v.trips[0]
			if tr.Reconstructed || !near(tr.StartSoC, tt.startSoC, 0) || !near(tr.StartRangeKm, tt.startRange, 0) || !near(tr.EndSoC, tt.endSoC, 0) {
				t.Errorf("trip SoC %+v (range %+v) → %+v; want %v (%v) → %v",
					tr.StartSoC, tr.StartRangeKm, tr.EndSoC, tt.startSoC, tt.startRange, tt.endSoC)
			}
			wantEnergy := (tt.startSoC - tt.endSoC) * 0.43
			if !near(tr.EnergyKWh, wantEnergy, 0.01) {
				t.Errorf("energy %+v, want %.2f kWh", tr.EnergyKWh, wantEnergy)
			}
			checkRebuildOf(t, st, d, "f")
		})
	}
}
