package scenario

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"runsten/internal/simulator/vehicle"
)

const commute = `
vin: YV1SMLT0000DT0001
start: 2026-09-28T05:00:00Z
vehicle:
  profile: bev-generic
  batteryKWh: 80
  consumptionKWhPer100km: 20
  soc: 60
  odometerKm: 1000
  place: home
places:
  home: { lat: 45.7640, lon: 4.8357 }
  work: { lat: 45.7797, lon: 4.9270 }
steps:
  - park: { duration: 1h }
  - drive: { to: work, distanceKm: 40, duration: 40m }
  - park: { duration: 1h }
  - charge: { type: AC, powerKW: 8, untilSoc: 80 }
`

var start = time.Date(2026, 9, 28, 5, 0, 0, 0, time.UTC)

func mustSimulation(t *testing.T, src string) *Simulation {
	t.Helper()
	sc, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	sim, err := NewSimulation(sc, vehicle.DefaultUploadPolicy())
	if err != nil {
		t.Fatal(err)
	}
	return sim
}

func TestParseRejectsInvalidScenarios(t *testing.T) {
	tests := []struct {
		name    string
		replace [2]string
		wantErr string
	}{
		{"vin with I", [2]string{"YV1SMLT0000DT0001", "YV1SIMT0000DT0001"}, "vin"},
		{"unknown profile", [2]string{"bev-generic", "tesla"}, "unknown profile"},
		{"unknown starting place", [2]string{"place: home", "place: moon"}, "starting place"},
		{"unknown destination", [2]string{"to: work", "to: moon"}, "drive.to"},
		{"zero duration", [2]string{"duration: 1h }\n  - drive", "duration: 0s }\n  - drive"}, "park.duration"},
		{"standby loss not a number", [2]string{"- park: { duration: 1h }\n  - charge", "- park: { duration: 1h, socLoss: .nan }\n  - charge"}, "park.socLoss"},
		{"negative standby loss", [2]string{"- park: { duration: 1h }\n  - charge", "- park: { duration: 1h, socLoss: -1 }\n  - charge"}, "park.socLoss"},
		{"unknown opening", [2]string{"- park: { duration: 1h }\n  - charge", "- park: { duration: 1h, open: [boot] }\n  - charge"}, "park.open"},
		{"zero distance", [2]string{"distanceKm: 40", "distanceKm: 0"}, "drive.distanceKm"},
		{"invalid charge type", [2]string{"type: AC", "type: XX"}, "charge.type"},
		{"zero power", [2]string{"powerKW: 8", "powerKW: 0"}, "charge.powerKW"},
		{"target out of bounds", [2]string{"untilSoc: 80", "untilSoc: 120"}, "charge.untilSoc"},
		{"double step", [2]string{"- park: { duration: 1h }\n  - drive", "- park: { duration: 1h }\n    charge: { type: AC, powerKW: 1, untilSoc: 50 }\n  - drive"}, "exactly one"},
		{"unknown field", [2]string{"soc: 60", "soc: 60\n  color: red"}, "color"},
		{"unknown brand", [2]string{"vin: ", "brand: rivian\nvin: "}, "brand"},
		{"refused polestar", [2]string{"vin: ", "brand: polestar\nmarketRefused: true\nvin: "}, "marketRefused"},
		{"refused tesla", [2]string{"vin: ", "brand: tesla\nmarketRefused: true\nvin: "}, "marketRefused"},
		{"polestar_id of a volvo", [2]string{"vin: ", "source: polestar_id\nvin: "}, "source"},
		{"unknown source", [2]string{"vin: ", "brand: polestar\nsource: portal\nvin: "}, "source"},
		{"unknown powertrain", [2]string{"soc: 60", "soc: 60\n  powertrain: diesel"}, "vehicle.powertrain"},
		{"hybrid tesla", [2]string{"vin: YV1SMLT0000DT0001\nstart: 2026-09-28T05:00:00Z\nvehicle:\n", "brand: tesla\nvin: YV1SMLT0000DT0001\nstart: 2026-09-28T05:00:00Z\nvehicle:\n  powertrain: plugin_hybrid\n"}, "vehicle.powertrain"},
		{"hold SoC of an electric car", [2]string{"soc: 60", "soc: 60\n  holdSoc: 2"}, "vehicle.holdSoc"},
		{"tank of an electric car", [2]string{"soc: 60", "soc: 60\n  tankL: 60"}, "vehicle.tankL"},
		{"fuel of an electric car", [2]string{"soc: 60", "soc: 60\n  fuelL: 10"}, "vehicle.fuelL"},
		{"fuel over the tank", [2]string{"soc: 60", "soc: 60\n  powertrain: plugin_hybrid\n  fuelL: 61"}, "vehicle.fuelL"},
		{"negative tank", [2]string{"soc: 60", "soc: 60\n  powertrain: plugin_hybrid\n  tankL: -1"}, "vehicle.tankL"},
		{"refuel of an electric car", [2]string{"- park: { duration: 1h }\n  - charge", "- refuel: { litres: 40, duration: 5m }\n  - charge"}, "refuel: a plug-in hybrid's"},
		{"engine charge of an electric car", [2]string{"distanceKm: 40", "distanceKm: 40, engineChargeKWhPer100km: 30"}, "engineChargeKWhPer100km"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Replace(commute, tt.replace[0], tt.replace[1], 1)
			if src == commute {
				t.Fatalf("replacement had no effect: %q", tt.replace[0])
			}
			_, err := Parse([]byte(src))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestParkLeftOpen: a park step leaves the vehicle unlocked, a window open, from its
// start; the next drive closes it.
func TestParkLeftOpen(t *testing.T) {
	src := strings.Replace(commute, "- park: { duration: 1h }\n  - charge", "- park: { duration: 1h, unlocked: true, open: [front_left_window] }\n  - charge", 1)
	at := start.Add(1*time.Hour + 41*time.Minute) // parked at work
	if s := mustSimulation(t, src).StateAt(at); s.Locked || !s.IsOpen("front_left_window") {
		t.Errorf("left open: %+v", s)
	}
	// Without it, the drive's end left it locked and closed.
	if s := mustSimulation(t, commute).StateAt(at); !s.Locked || s.Open != 0 {
		t.Errorf("closed: %+v", s)
	}
}

// TestParkSoCLoss: a park step loses its points evenly, each uploaded within a minute of its crossing,
// whatever the times the simulation is read at; the next step starts from what is left.
func TestParkSoCLoss(t *testing.T) {
	src := strings.Replace(commute, "- park: { duration: 1h }\n  - charge", "- park: { duration: 1h, socLoss: 2 }\n  - charge", 1)
	parked := start.Add(1*time.Hour + 40*time.Minute) // at work, at 50 %
	sim := mustSimulation(t, src)
	if soc := sim.StateAt(parked.Add(30 * time.Minute)).SoC; math.Abs(soc-49) > 1e-6 {
		t.Errorf("SoC half way = %v, want 49", soc)
	}
	r := sim.ReportAt(parked.Add(59 * time.Minute))
	if int(r.Energy.SoC) != 48 || r.EnergyAt.Before(parked.Add(30*time.Minute)) || r.EnergyAt.After(parked.Add(31*time.Minute)) {
		t.Errorf("49 → 48 %% uploaded at %v with %v %%, want just after %v", r.EnergyAt, r.Energy.SoC, parked.Add(30*time.Minute))
	}
	// Read once at the end, or every 7 minutes: the same state.
	other := mustSimulation(t, src)
	for at := start; at.Before(parked.Add(time.Hour)); at = at.Add(7 * time.Minute) {
		other.ReportAt(at)
	}
	end := parked.Add(time.Hour)
	if a, b := sim.StateAt(end).SoC, other.StateAt(end).SoC; math.Abs(a-48) > 1e-6 || math.Abs(a-b) > 1e-9 {
		t.Errorf("SoC at the end = %v and %v, want 48", a, b)
	}
	// The charge that follows starts from it.
	if r := sim.ReportAt(end.Add(time.Minute)); r.Energy.Charging != vehicle.Charging || r.Energy.SoC < 48 || r.Energy.SoC > 49 {
		t.Errorf("charge after the loss: %+v", r.Energy)
	}
}

func TestParseAPI(t *testing.T) {
	sc, err := Parse([]byte(commute + `api:
  dailyQuota: 0
  tokenTTL: 30m
  errorRate: 0.1
  latency: 200ms
  outages:
    - { after: 1h, duration: 40m }
`))
	if err != nil {
		t.Fatal(err)
	}
	a := sc.API
	if a.DailyQuota == nil || *a.DailyQuota != 0 || a.PerMinute != nil || a.TokenTTL != 30*time.Minute ||
		a.ErrorRate != 0.1 || a.Latency != 200*time.Millisecond ||
		len(a.Outages) != 1 || a.Outages[0] != (Outage{After: time.Hour, Duration: 40 * time.Minute}) {
		t.Errorf("api = %+v", a)
	}

	for name, bad := range map[string]string{
		"negative quota":          "api: { dailyQuota: -1 }",
		"rate out of bounds":      "api: { errorRate: 1.5 }",
		"negative latency":        "api: { latency: -1s }",
		"outage without duration": "api: { outages: [ { after: 1h } ] }",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(commute + bad + "\n")); err == nil || !strings.Contains(err.Error(), "api.") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestBrand(t *testing.T) {
	for brand, want := range map[string]string{"": BrandVolvo, "brand: volvo\n": BrandVolvo, "brand: polestar\n": BrandPolestar, "brand: tesla\n": BrandTesla, "brand: bmw\n": BrandBMW, "brand: mini\n": BrandMini} {
		sc, err := Parse([]byte(brand + commute))
		if err != nil {
			t.Fatal(err)
		}
		sim, err := NewSimulation(sc, vehicle.DefaultUploadPolicy())
		if err != nil {
			t.Fatal(err)
		}
		if sim.Brand() != want {
			t.Errorf("%q: brand %q, want %q", brand, sim.Brand(), want)
		}
	}
}

func TestParseRejectsEmptySteps(t *testing.T) {
	head, _, _ := strings.Cut(commute, "steps:")
	src := head + "steps: []\n"
	if _, err := Parse([]byte(src)); err == nil || !strings.Contains(err.Error(), "no steps") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseVehicleUsableAndFade(t *testing.T) {
	// Absent: both zero, the vehicle's defaults (the SoC spans batteryKWh, no fade).
	sc, err := Parse([]byte(commute))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Vehicle.UsableKWh != 0 || sc.Vehicle.FadePerYear != 0 {
		t.Fatalf("usableKWh = %v, fadePerYear = %v, want the defaults 0 and 0",
			sc.Vehicle.UsableKWh, sc.Vehicle.FadePerYear)
	}

	src := strings.Replace(commute, "batteryKWh: 80", "batteryKWh: 80\n  usableKWh: 64\n  fadePerYear: 0.02", 1)
	sc, err = Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Vehicle.UsableKWh != 64 || sc.Vehicle.FadePerYear != 0.02 {
		t.Errorf("usableKWh = %v, fadePerYear = %v, want 64 and 0.02",
			sc.Vehicle.UsableKWh, sc.Vehicle.FadePerYear)
	}
}

func TestCommuteDay(t *testing.T) {
	sim := mustSimulation(t, commute)

	// During the initial parking, nothing moves and nothing is uploaded.
	r := sim.ReportAt(start.Add(30 * time.Minute))
	if !r.StatusAt.Equal(start) || r.Status.Driving {
		t.Fatalf("parked: %+v at %v", r.Status, r.StatusAt)
	}

	// Mid-trip: the vehicle is driving, the odometer was uploaded recently, the position was not.
	mid := start.Add(time.Hour + 20*time.Minute)
	r = sim.ReportAt(mid)
	if !r.Status.Driving {
		t.Fatal("vehicle should be driving mid-trip")
	}
	if age := mid.Sub(r.StatusAt); age > time.Minute {
		t.Errorf("status uploaded %v ago, want <= 1 min", age)
	}
	if !r.LocationAt.Equal(start) {
		t.Errorf("position uploaded at %v, want %v (no upload while driving)", r.LocationAt, start)
	}
	if got := r.Status.OdometerKm; math.Abs(got-1020) > 1 {
		t.Errorf("odometer uploaded = %v, want ~1020", got)
	}

	// Trip ends at 05:00 + 1h40.
	arrival := start.Add(time.Hour + 40*time.Minute)
	r = sim.ReportAt(arrival.Add(time.Minute))
	if !r.LocationAt.Equal(arrival) || r.Location.Lat != 45.7797 {
		t.Fatalf("position %v uploaded at %v, want work at %v", r.Location, r.LocationAt, arrival)
	}
	if trip := r.Status.LastTrip; math.Abs(trip.DistanceKm-40) > 1e-6 || trip.Duration != 40*time.Minute {
		t.Errorf("last trip = %+v", trip)
	}
	// 40 km × 20 kWh/100 km = 8 kWh = 10 % of 80 kWh.
	if soc := sim.State().SoC; math.Abs(soc-50) > 1e-6 {
		t.Errorf("SoC after trip = %v, want 50", soc)
	}

	// Charge: plugged in at 05:00 + 2h40, 8 kW, from 50 to 80 % = 24 kWh = 3 h.
	plug := arrival.Add(time.Hour)
	st := sim.StatusAt(plug.Add(time.Hour))
	if st.Step != 3 || st.Finished {
		t.Fatalf("step = %+v, want charge in progress", st)
	}
	r = sim.ReportAt(plug.Add(time.Hour))
	if r.Energy.Charging != vehicle.Charging || !r.Energy.PluggedIn {
		t.Errorf("charging: %+v", r.Energy)
	}

	end := plug.Add(3 * time.Hour)
	st = sim.StatusAt(end.Add(time.Hour))
	if !st.Finished || st.Step != 4 || st.Steps != 4 {
		t.Fatalf("end: %+v", st)
	}
	r = sim.ReportAt(end.Add(time.Hour))
	if r.Energy.Charging != vehicle.Done || r.Energy.SoC != 80 {
		t.Errorf("end of charge: %+v", r.Energy)
	}
	if d := r.EnergyAt.Sub(end); d < 0 || d > 2*time.Second {
		t.Errorf("end of charge uploaded at %v, want ~%v", r.EnergyAt, end)
	}
}

func TestReportAtIsMonotonic(t *testing.T) {
	sim := mustSimulation(t, commute)
	later := start.Add(3 * time.Hour)
	a := sim.ReportAt(later)
	b := sim.ReportAt(start) // a past time does not move the simulation backwards
	if !a.StatusAt.Equal(b.StatusAt) || a.Status.OdometerKm != b.Status.OdometerKm {
		t.Fatalf("simulation went backwards: %v then %v", a.StatusAt, b.StatusAt)
	}
}

func TestSmallStepsEqualOneBigStep(t *testing.T) {
	a := mustSimulation(t, commute)
	b := mustSimulation(t, commute)
	end := start.Add(8 * time.Hour)
	for at := start; at.Before(end); at = at.Add(7 * time.Minute) {
		a.ReportAt(at)
	}
	ra, rb := a.ReportAt(end), b.ReportAt(end)
	if math.Abs(ra.Energy.SoC-rb.Energy.SoC) > 1e-6 || ra.Status.OdometerKm != rb.Status.OdometerKm {
		t.Fatalf("result depends on polling rate: %+v vs %+v", ra.Energy, rb.Energy)
	}
}

func TestShippedScenariosAreValid(t *testing.T) {
	files, err := filepath.Glob("../../../scenarios/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no scenario found (%v)", err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			data, err := os.ReadFile(f) //nolint:gosec // path comes from a glob over the repository
			if err != nil {
				t.Fatal(err)
			}
			sim := mustSimulation(t, string(data))
			if st := sim.StatusAt(sim.sc.Start.Add(72 * time.Hour)); !st.Finished {
				t.Errorf("scenario not finished after 72h: %+v", st)
			}
			if sim.VIN() == "" {
				t.Error("empty VIN")
			}
		})
	}
}

func TestStateAt(t *testing.T) {
	sim := mustSimulation(t, strings.Replace(commute, "batteryKWh: 80", "trim: 74d\n  batteryKWh: 80", 1))
	// Mid-trip, 20 km driven: the actual odometer, not the one last uploaded.
	st := sim.StateAt(start.Add(time.Hour + 20*time.Minute))
	if !st.Driving || math.Abs(st.OdometerKm-1020) > 1e-6 || math.Abs(st.SpeedKmh-60) > 1e-6 {
		t.Errorf("mid-trip: driving %v, odometer %v, speed %v; want true, 1020, 60", st.Driving, st.OdometerKm, st.SpeedKmh)
	}
	if trim := sim.ReportAt(start.Add(time.Hour + 20*time.Minute)).Spec.Trim; trim != "74d" {
		t.Errorf("trim %q, want 74d", trim)
	}
}

// A plug-in hybrid's engine holds its empty battery at 2 % unless the scenario says.
func TestPlugInHybridSpec(t *testing.T) {
	tests := []struct {
		name, add string
		hybrid    bool
		hold      float64
	}{
		{"electric by default", "", false, 0},
		{"electric", "\n  powertrain: electric", false, 0},
		{"plug-in hybrid", "\n  powertrain: plugin_hybrid", true, 2},
		{"its own hold", "\n  powertrain: plugin_hybrid\n  holdSoc: 15", true, 15},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := mustSimulation(t, strings.Replace(commute, "soc: 60", "soc: 60"+tt.add, 1)).ReportAt(start).Spec
			if spec.PlugInHybrid != tt.hybrid || spec.HoldSoC != tt.hold {
				t.Errorf("plug-in hybrid %v, hold %v; want %v, %v", spec.PlugInHybrid, spec.HoldSoC, tt.hybrid, tt.hold)
			}
		})
	}
}

// hybridRefuel is the commute as a plug-in hybrid's, filled up instead of charged.
func hybridRefuel(refuel string) string {
	src := strings.Replace(commute, "soc: 60", "soc: 60\n  powertrain: plugin_hybrid\n  tankL: 55\n  fuelL: 14", 1)
	return strings.Replace(src, "charge: { type: AC, powerKW: 8, untilSoc: 80 }", "refuel: { "+refuel+" }", 1)
}

func TestParseRejectsInvalidRefuels(t *testing.T) {
	tests := []struct{ name, refuel, wantErr string }{
		{"nothing", "litres: 0, duration: 5m", "refuel.litres"},
		{"over the tank", "litres: 56, duration: 5m", "refuel.litres"},
		{"not a number", "litres: .nan, duration: 5m", "refuel.litres"},
		{"no duration", "litres: 40", "refuel.duration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse([]byte(hybridRefuel(tt.refuel))); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// The refuel step starts 2h40 in: the tank is filled then, and the step lasts its
// duration however the simulation is read.
func TestRefuelStep(t *testing.T) {
	sim := mustSimulation(t, hybridRefuel("litres: 40, duration: 5m"))
	at := start.Add(2*time.Hour + 40*time.Minute)
	if l := sim.StateAt(at).FuelL; l != 14 {
		t.Fatalf("tank %v l before the refuel, want 14", l)
	}
	if st := sim.StatusAt(at.Add(time.Minute)); st.Step != 3 || st.Finished {
		t.Errorf("during the refuel: %+v", st)
	}
	if l := sim.State().FuelL; l != 54 {
		t.Errorf("tank %v l, want 54", l)
	}
	if st := sim.StatusAt(at.Add(5 * time.Minute)); !st.Finished {
		t.Errorf("after the refuel: %+v", st)
	}
	if r := sim.ReportAt(at.Add(time.Hour)); r.Status.FuelGaugeL != 14 {
		t.Errorf("told %v l parked, want still 14", r.Status.FuelGaugeL)
	}
}

// A plug-in hybrid's tank is of 60 l unless the scenario says.
func TestDefaultTank(t *testing.T) {
	sim := mustSimulation(t, strings.Replace(commute, "soc: 60", "soc: 60\n  powertrain: plugin_hybrid", 1))
	if r := sim.ReportAt(start); r.Spec.TankL != 60 || r.Status.FuelL != 0 {
		t.Errorf("tank of %v l holding %v, want 60 and none", r.Spec.TankL, r.Status.FuelL)
	}
}
