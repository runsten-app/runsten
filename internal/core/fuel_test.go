package core

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestTripFuel(t *testing.T) {
	meter := func(km, average float64) fuelMeter {
		return fuelMeterOf(Snapshot{TripMeterKm: val(km), ConsumptionLPer100km: val(average)})
	}
	none := fuelMeter{}
	for _, tt := range []struct {
		name          string
		before, after fuelMeter
		distance      Value[float64]
		want          Value[Fuel]
	}{
		{"what the meter gained", meter(80, 7.5), meter(145, 7.8), val(65), known(Fuel{5.31, 0.1125})},
		{"the meter started again with the trip", meter(145, 7.8), meter(64.2, 8), val(65), known(Fuel{5.136, 0.0321})},
		{"nothing read before, all of a new meter", none, meter(64.2, 8), val(65), known(Fuel{5.136, 0.0321})},
		{"nothing read before, a longer meter", none, meter(145, 7.8), val(65), Value[Fuel]{}},
		{"started again on the way", meter(145, 7.8), meter(20, 8), val(65), Value[Fuel]{}},
		{"another drive in the meter too", meter(80, 7.5), meter(160, 7.8), val(65), Value[Fuel]{}},
		{"the odometer's whole kilometres", meter(80, 7.5), meter(83.5, 7.5), val(5), known(Fuel{0.2625, 0.08175})},
		{"further from the odometer than they explain", meter(80, 7.5), meter(83.4, 7.5), val(5), Value[Fuel]{}},
		// A meter of 1 km before: both explain 3 km, the gain better than all of it.
		{"both fit, the closer", meter(1, 0), meter(4, 5), val(3), known(Fuel{0.2, 0.0025})},
		{"both fit, all of a new meter the closer", meter(1, 9), meter(3, 5), val(3), known(Fuel{0.15, 0.0015})},
		{"the average's rounding takes some back", meter(100, 7.5), meter(105, 7.1), val(5), known(Fuel{0, 0.1025})},
		{"lost more than its rounding explains", meter(50, 8), meter(55, 6), val(5), Value[Fuel]{}},
		// It started again, then: all of it fits the distance as well.
		{"lost more, all of a new meter fits", meter(1, 50), meter(4, 5), val(3), known(Fuel{0.2, 0.002})},
		{"no distance", meter(80, 7.5), meter(145, 7.8), Value[float64]{}, Value[Fuel]{}},
		{"no average", meter(80, 7.5), fuelMeter{km: val(145)}, val(65), Value[Fuel]{}},
		{"no average before", fuelMeter{km: val(80)}, meter(145, 7.8), val(65), Value[Fuel]{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := tripFuel(tt.before, tt.after, tt.distance, DefaultParams())
			got.V.Litres, got.V.ErrorL = math.Round(got.V.Litres*1e4)/1e4, math.Round(got.V.ErrorL*1e5)/1e5
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The fuel of the trips a derivation finds, in one go and reading by reading: one seen
// driving, one the odometer reveals, and none for a car without a tank.
func TestDeriveTripFuel(t *testing.T) {
	records := func(p Powertrain) []Record {
		return []Record{
			rec(0, 0, powertrain(p)),
			rec(0, 0, engine(EngineStopped)),
			rec(0, 5, useAt(12, 6, 500, 0)), rec(0, 5, odoAt(1000, 0)), rec(0, 5, loc(home, m(0))),
			// Seen driving 40 km; the statistics are read on the way too.
			rec(10, 10, engine(EngineRunning)),
			rec(20, 20, useAt(25, 6.5, 480, 20)),
			rec(41, 41, engine(EngineStopped)),
			rec(42, 42, useAt(52, 7, 450, 41)), rec(42, 42, odoAt(1040, 41)), rec(42, 42, loc(work, m(41))),
			rec(100, 400, useAt(52, 7, 450, 41)), rec(100, 400, odoAt(1040, 41)),
			// 9 km revealed by the odometer, hours later: the meter started again.
			rec(460, 460, useAt(9.3, 5, 440, 450)), rec(461, 461, odoAt(1049, 450)), rec(461, 461, loc(home, m(450))),
			rec(520, 520, useAt(9.3, 5, 440, 450)), rec(521, 521, odoAt(1049, 450)),
			rec(600, 600, engine(EngineStopped)),
		}
	}
	litres := func(rs []Record) []Value[float64] {
		p := DefaultParams()
		full := derived(t, rs, Cursor{}, p, nil).Trips
		if inc := incremental(t, rs, p).Trips; !reflect.DeepEqual(inc, full) {
			t.Errorf("incremental:\n%+v\nrebuild:\n%+v", inc, full)
		}
		var out []Value[float64]
		for _, tr := range full {
			out = append(out, Value[float64]{V: math.Round(tr.Fuel.V.Litres*1000) / 1000, OK: tr.Fuel.OK})
		}
		return out
	}
	// 3.64 − 0.72 l, then all of the new meter.
	if got, want := litres(records(PlugInHybrid)), []Value[float64]{val(2.92), val(0.465)}; !reflect.DeepEqual(got, want) {
		t.Errorf("a plug-in hybrid's: %+v, want %+v", got, want)
	}
	if got, want := litres(records(Electric)), make([]Value[float64], 2); !reflect.DeepEqual(got, want) {
		t.Errorf("an electric car's: %+v", got)
	}
}

// A trip whose own statistics are not read by its end takes none of a trip before: not
// those of one as long, nor nothing burned for one as short as the odometer's rounding.
func TestDeriveTripFuelStale(t *testing.T) {
	for name, distance := range map[string]float64{"as long as the trip before": 20, "of a kilometre": 1} {
		trips := derived(t, []Record{
			rec(0, 0, powertrain(PlugInHybrid)), rec(0, 0, engine(EngineStopped)),
			rec(0, 5, useAt(300, 6, 500, 0)), rec(0, 5, odoAt(1000, 0)), rec(0, 5, loc(home, m(0))),
			rec(10, 10, engine(EngineRunning)), rec(41, 41, engine(EngineStopped)),
			rec(42, 700, useAt(20, 7.5, 450, 41)), rec(42, 42, odoAt(1020, 41)), rec(42, 42, loc(work, m(41))),
			rec(500, 500, engine(EngineRunning)), rec(541, 541, engine(EngineStopped)),
			rec(542, 700, odoAt(1020+distance, 541)), rec(542, 700, loc(home, m(541))), rec(700, 700, engine(EngineStopped)),
		}, Cursor{}, DefaultParams(), nil).Trips
		if len(trips) != 2 || trips[0].Fuel != known(Fuel{1.5, 0.01}) || trips[1].DistanceKm != val(distance) || trips[1].Fuel.OK {
			t.Errorf("%s: %+v", name, trips)
		}
	}
}

// A trip nothing saw, right after another: the meter it started from is the one read since
// the odometer, or none, never that of a drive before.
func TestDeriveTripFuelBefore(t *testing.T) {
	records := func(second ...Record) []Record {
		return slices.Concat([]Record{
			rec(0, 0, powertrain(PlugInHybrid)), rec(0, 0, engine(EngineStopped)),
			rec(0, 5, odoAt(1000, 0)), rec(0, 5, useAt(20, 7.5, 500, 0)), rec(0, 5, loc(home, m(0))), // 1.5 l
			// 20 km on the battery, from a new meter.
			rec(600, 600, engine(EngineRunning)), rec(631, 631, engine(EngineStopped)),
			rec(632, 632, odoAt(1020, 631)),
		}, second, []Record{
			// 3 km more, within the hour and unseen: 0.23 l in the meter that went on.
			rec(690, 690, odoAt(1023, 680)), rec(691, 691, useAt(23, 1, 495, 680)), rec(691, 691, loc(work, m(680))),
			rec(900, 900, engine(EngineStopped)),
		})
	}
	for name, tt := range map[string]struct {
		records []Record
		want    Value[Fuel]
	}{
		"read after the odometer": {records(rec(633, 633, useAt(20, 0, 500, 631))), known(Fuel{0.23, 0.0215})},
		"not read since":          {records(), Value[Fuel]{}},
	} {
		trips := derived(t, tt.records, Cursor{}, DefaultParams(), nil).Trips
		if inc := incremental(t, tt.records, DefaultParams()).Trips; !reflect.DeepEqual(inc, trips) {
			t.Errorf("%s, incremental:\n%+v\nrebuild:\n%+v", name, inc, trips)
		}
		if len(trips) != 2 {
			t.Fatalf("%s: %+v", name, trips)
		}
		got := trips[1].Fuel
		got.V.Litres, got.V.ErrorL = math.Round(got.V.Litres*1e4)/1e4, math.Round(got.V.ErrorL*1e5)/1e5
		if trips[1].DistanceKm != val(3) || got != tt.want {
			t.Errorf("%s: %+v, want %+v", name, trips[1], tt.want)
		}
	}
}

func TestFuelElectric(t *testing.T) {
	for f, want := range map[Fuel]bool{
		{0, 0.02}: true, {0.1, 0.1}: true, {0.11, 0}: false,
		{0, 0.11}: false, // a long meter: it cannot tell
	} {
		if f.Electric() != want {
			t.Errorf("%+v: electric %v", f, !want)
		}
	}
}

// The fuel sums what is known; its averages take the trips that moved, and a consumption
// of electricity only those the engine had no part in.
func TestSummarizeFuel(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	burned := func(litres float64, t Trip) Trip {
		t.Fuel = known(Fuel{Litres: litres, ErrorL: 0.01})
		return t
	}
	trips := []Trip{
		burned(5, drive(h(0), h(1), 90, 12, 80, 40)),
		burned(0, drive(h(2), h(3), 10, 2.5, 40, 30)),
		burned(0.05, with(drive(h(4), h(5), 20, 0, 30, 30), func(t *Trip) { t.EnergyKWh = Value[float64]{} })),
		burned(0.3, with(drive(h(6), h(7), 0, 1, 30, 29), func(t *Trip) { t.DistanceKm = Value[float64]{} })),
		burned(0, drive(h(8), h(9), 0, 1, 29, 28)), // warmed, not driven
		drive(h(10), h(11), 30, 3, 28, 18),
	}
	s, err := Summarize(trips, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	want := FuelStats{
		Litres: 5.35, Unknown: 1, LPer100km: val(5.05 * 100 / 120),
		Electric: ElectricStats{Count: 3, DistanceKm: 30, KWhPer100km: val(25)},
	}
	for name, got := range map[string]FuelStats{
		"totals": s.Totals.Trips.Fuel, "day": s.Buckets[0].Trips.Fuel, "without consumption": s.WithoutConsumption().Totals.Trips.Fuel,
	} {
		got.Litres = math.Round(got.Litres*1000) / 1000
		got.LPer100km.V, want.LPer100km.V = math.Round(got.LPer100km.V*1000)/1000, math.Round(want.LPer100km.V*1000)/1000
		if got != want {
			t.Errorf("%s: %+v\nwant %+v", name, got, want)
		}
	}
	if s, _ := Summarize(nil, nil, Costs{}, nil, nil, nil, h(0), h(1), paris, BucketDay, ChargesAt{}, DefaultParams()); s.Totals.Trips.Fuel != (FuelStats{}) {
		t.Errorf("over no trip: %+v", s.Totals.Trips.Fuel)
	}
}
