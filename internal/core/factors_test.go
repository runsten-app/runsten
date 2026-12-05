package core

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// truth is the consumption a synthetic vehicle drives at, in kWh/100 km: a usual 15, a
// fixed cost of 8 kWh/100 km × km (0.08 kWh a trip), 0.0006 per (km/h)², 0.35 per °C
// below 15 and 0.2 per °C above 25.
var truth = struct{ base, length, speed, cold, heat float64 }{15, 8, 0.0006, 0.35, 0.2}

func truthOf(km, v, temp float64) float64 {
	return truth.base + truth.length/km + truth.speed*v*v +
		truth.cold*math.Max(0, 15-temp) + truth.heat*math.Max(0, temp-25)
}

var factorsT0 = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// synthetic is n trips over two years from factorsT0, each with its exact times: the
// seasons' temperature, lengths from 2.5 to 80 km, speeds that grow with the length,
// and a noise that shrinks with it, as the state of charge's rounding does.
func synthetic(n int, seed uint64) []Trip {
	r := rand.New(rand.NewPCG(seed, 7)) //nolint:gosec // reproducible test data
	var trips []Trip
	step := 730 * 24 * time.Hour / time.Duration(n)
	for i := range n {
		at := factorsT0.Add(time.Duration(i) * step)
		day := at.Sub(factorsT0).Hours() / 24
		temp := 12 - 15*math.Cos(2*math.Pi*day/365) + r.NormFloat64()*3
		km := math.Exp(math.Log(2.5) + r.Float64()*(math.Log(80)-math.Log(2.5)))
		v := math.Min(130, math.Max(12, 22+0.9*km+r.NormFloat64()*10))
		c := truthOf(km, v, temp) + r.NormFloat64()*6/math.Sqrt(km)
		end := at.Add(time.Duration(km / v * float64(time.Hour)))
		trips = append(trips, Trip{
			DetectedAt: end, Start: Bounds{After: at, Before: at}, End: Bounds{After: end, Before: end},
			DistanceKm: Some(km, time.Time{}), EnergyKWh: Some(c*km/100, time.Time{}),
			OutsideTempC: Some(temp, time.Time{}),
		})
	}
	return trips
}

var (
	fitWindow = Interval{From: factorsT0, To: factorsT0.AddDate(2, 0, 0)}
	january   = Interval{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)}
	july      = Interval{From: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}
)

// trueEffects are the weights the truth gives each factor over the period against the
// fit, by distance, as ExplainConsumption defines them.
func trueEffects(trips []Trip, fit, period Interval) map[Factor]float64 {
	mean := func(in Interval, term func(km, v, temp float64) float64) float64 {
		var sum, km float64
		for _, t := range trips {
			if t.Start.After.Before(in.From) || !t.Start.After.Before(in.To) {
				continue
			}
			d := t.DistanceKm.V
			v := d / t.End.After.Sub(t.Start.After).Hours()
			sum += d * term(d, v, t.OutsideTempC.V)
			km += d
		}
		return sum / km
	}
	effect := func(b float64, term func(km, v, temp float64) float64) float64 {
		return b * (mean(period, term) - mean(fit, term))
	}
	return map[Factor]float64{
		FactorCold:       effect(truth.cold, func(_, _, t float64) float64 { return math.Max(0, 15-t) }),
		FactorHeat:       effect(truth.heat, func(_, _, t float64) float64 { return math.Max(0, t-25) }),
		FactorTripLength: effect(truth.length, func(km, _, _ float64) float64 { return 1 / km }),
		FactorSpeed:      effect(truth.speed, func(_, v, _ float64) float64 { return v * v }),
	}
}

func TestExplainConsumptionRecoversTheFactors(t *testing.T) {
	trips := synthetic(600, 1)
	for _, tt := range []struct {
		name   string
		period Interval
	}{{"january", january}, {"july", july}} {
		t.Run(tt.name, func(t *testing.T) {
			got := ExplainConsumption(trips, nil, fitWindow, tt.period, DefaultFactorParams())
			if got.Status != FactorsOK || got.FitTrips != 600 || got.PeriodTrips != got.PeriodTripsTotal || got.PeriodTrips < 10 {
				t.Fatalf("status %s, fit %d, period %d of %d", got.Status, got.FitTrips, got.PeriodTrips, got.PeriodTripsTotal)
			}
			want := trueEffects(trips, fitWindow, tt.period)
			sum := 0.0
			for _, f := range got.Factors {
				if f.Status != FactorOK || !f.Effect.OK {
					t.Fatalf("%s: %+v", f.Factor, f)
				}
				// The truth within the 90 % interval.
				if w := want[f.Factor]; w < f.Low.V || w > f.High.V {
					t.Errorf("%s: %.3f, want %.3f within [%.3f, %.3f]", f.Factor, f.Effect.V, w, f.Low.V, f.High.V)
				}
				if f.Low.V > f.Effect.V || f.High.V < f.Effect.V || f.Significant != (f.Low.V > 0 || f.High.V < 0) {
					t.Errorf("%s: interval %+v", f.Factor, f)
				}
				sum += f.Effect.V
			}
			// The usual consumption is the fit's by distance, and it all adds up.
			var e, km float64
			for _, tr := range trips {
				e += tr.EnergyKWh.V
				km += tr.DistanceKm.V
			}
			if math.Abs(got.Usual.V-100*e/km) > 1e-9 {
				t.Errorf("usual %v, want %v", got.Usual.V, 100*e/km)
			}
			if math.Abs(got.Usual.V+sum+got.Rest.V-got.Actual.V) > 1e-9 {
				t.Errorf("%v + %v + %v != %v", got.Usual.V, sum, got.Rest.V, got.Actual.V)
			}
			if ls := got.LengthAndSpeed; !ls.OK || math.Abs(ls.V.Effect-got.Factors[2].Effect.V-got.Factors[3].Effect.V) > 1e-9 ||
				ls.V.Offset != (got.Factors[2].Effect.V*got.Factors[3].Effect.V < 0) {
				t.Errorf("length and speed %+v", ls)
			}
		})
	}
	// January costs: the cold weighs, surely, and the means say why.
	got := ExplainConsumption(trips, nil, fitWindow, january, DefaultFactorParams())
	cold := got.Factors[0]
	if cold.Factor != FactorCold || !cold.Significant || cold.Effect.V <= 0 || cold.PeriodMean.V >= cold.UsualMean.V {
		t.Errorf("cold in January: %+v", cold)
	}
	if l := got.Factors[2]; l.Factor != FactorTripLength || !l.UsualMean.OK || l.UsualMean.V < 2.5 || l.UsualMean.V > 80 {
		t.Errorf("trip length: %+v", l)
	}
}

func TestExplainConsumptionGates(t *testing.T) {
	p := DefaultFactorParams()
	trips := synthetic(600, 2)
	t.Run("not enough trips", func(t *testing.T) {
		got := ExplainConsumption(trips[:99], nil, fitWindow, Interval{From: factorsT0, To: fitWindow.To}, p)
		if got.Status != FactorsNotEnoughTrips || got.FitTrips != 99 || got.Usual.OK || got.Rest.OK || len(got.Factors) != 4 {
			t.Fatalf("%+v", got)
		}
		for _, f := range got.Factors {
			if f.Effect.OK {
				t.Errorf("%s: an effect without enough trips", f.Factor)
			}
		}
	})
	t.Run("a period of a few trips", func(t *testing.T) {
		day := Interval{From: january.From, To: january.From.Add(48 * time.Hour)}
		got := ExplainConsumption(trips, nil, fitWindow, day, p)
		if got.Status != FactorsNotEnoughTripsInPeriod || got.FitTrips != 600 || got.PeriodTrips >= 10 || got.Actual.OK {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("a period of short trips", func(t *testing.T) {
		short := ExplainConsumption(only(trips, func(tr Trip) bool { return tr.DistanceKm.V < 4 }), nil, fitWindow, january, p)
		if short.Status != FactorsNotEnoughTrips {
			t.Fatalf("%+v", short.Status)
		}
		mixed := append(only(trips, func(tr Trip) bool { return !inside(tr, january) }),
			only(trips, func(tr Trip) bool { return inside(tr, january) && tr.DistanceKm.V < 4 })...)
		got := ExplainConsumption(mixed, nil, fitWindow, january, p)
		if got.Status != FactorsNotEnoughTripsInPeriod || got.PeriodDistanceKm >= 100 {
			t.Fatalf("%s over %v km", got.Status, got.PeriodDistanceKm)
		}
	})
}

func only(trips []Trip, keep func(Trip) bool) []Trip {
	var out []Trip
	for _, t := range trips {
		if keep(t) {
			out = append(out, t)
		}
	}
	return out
}

func inside(t Trip, in Interval) bool {
	return !t.Start.After.Before(in.From) && t.Start.After.Before(in.To)
}

func TestExplainConsumptionUnknownFactors(t *testing.T) {
	p := DefaultFactorParams()
	status := func(c ConsumptionFactors) map[Factor]FactorStatus {
		out := map[Factor]FactorStatus{}
		for _, f := range c.Factors {
			out[f.Factor] = f.Status
		}
		return out
	}
	t.Run("a vehicle that does not tell the temperature", func(t *testing.T) {
		trips := synthetic(600, 3)
		for i := range trips {
			if i%4 != 0 { // a quarter tells it: too few
				trips[i].OutsideTempC = Value[float64]{}
			}
		}
		got := ExplainConsumption(trips, nil, fitWindow, january, p)
		s := status(got)
		if got.Status != FactorsOK || got.FitTrips != 600 || s[FactorCold] != FactorNotTold || s[FactorHeat] != FactorNotTold ||
			s[FactorTripLength] != FactorOK || s[FactorSpeed] != FactorOK {
			t.Fatalf("%s, %d trips, %v", got.Status, got.FitTrips, s)
		}
		if c := got.Factors[0]; c.Effect.OK || c.UsualMean.OK || c.PeriodMean.OK {
			t.Errorf("cold not told: %+v", c)
		}
		// The cold lands in the rest, which still adds up.
		sum := got.Factors[2].Effect.V + got.Factors[3].Effect.V
		if math.Abs(got.Usual.V+sum+got.Rest.V-got.Actual.V) > 1e-9 || got.Rest.V <= 0 {
			t.Errorf("rest %v", got.Rest.V)
		}
	})
	t.Run("most trips tell it: those that do not are left out", func(t *testing.T) {
		trips := synthetic(600, 4)
		for i := range trips {
			if i%10 == 0 {
				trips[i].OutsideTempC = Value[float64]{}
			}
		}
		got := ExplainConsumption(trips, nil, fitWindow, january, p)
		if s := status(got); s[FactorCold] != FactorOK || got.LeftOut.TemperatureUnknown != 60 || got.FitTrips != 540 {
			t.Fatalf("%v, left out %+v, %d trips", s, got.LeftOut, got.FitTrips)
		}
	})
	t.Run("a vehicle that has seen neither cold nor heat, nor short trips", func(t *testing.T) {
		trips := synthetic(600, 5)
		for i := range trips {
			trips[i].OutsideTempC = Some(20.0, time.Time{})
			km := 30 + float64(i%5)
			trips[i].EnergyKWh = Some(trips[i].EnergyKWh.V/trips[i].DistanceKm.V*km, time.Time{})
			trips[i].DistanceKm = Some(km, time.Time{})
		}
		got := ExplainConsumption(trips, nil, fitWindow, january, p)
		s := status(got)
		if got.Status != FactorsOK || s[FactorCold] != FactorNotEnoughVariety || s[FactorHeat] != FactorNotEnoughVariety ||
			s[FactorTripLength] != FactorNotEnoughVariety || got.LengthAndSpeed.OK {
			t.Fatalf("%s %v", got.Status, s)
		}
		// Its means are still told.
		if c := got.Factors[0]; c.Effect.OK || !c.UsualMean.OK || c.UsualMean.V != 20 {
			t.Errorf("cold: %+v", c)
		}
	})
	t.Run("speeds all alike", func(t *testing.T) {
		trips := synthetic(600, 6)
		for i := range trips {
			trips[i].End.After = trips[i].Start.After.Add(time.Duration(trips[i].DistanceKm.V / 50 * float64(time.Hour)))
			trips[i].End.Before = trips[i].End.After
		}
		if s := status(ExplainConsumption(trips, nil, fitWindow, january, p)); s[FactorSpeed] != FactorNotEnoughVariety || s[FactorTripLength] != FactorOK {
			t.Fatalf("%v", s)
		}
	})
}

func TestExplainConsumptionLeavesOut(t *testing.T) {
	p := DefaultFactorParams()
	trips := synthetic(300, 8)
	at := func(i int) time.Time { return trips[i].Start.After }
	trips[0].Reconstructed = true
	trips[1].Import = Some(Import{Source: "teslamate", SourceID: "1"}, time.Time{})
	trips[2].EnergyKWh = Value[float64]{}
	trips[3].DistanceKm = Some(1.5, time.Time{})
	// A charge within the trip's bounds; one just after another trip does not count.
	charges := []Charge{
		{Start: Bounds{After: at(4).Add(time.Minute), Before: at(4).Add(2 * time.Minute)}, End: Bounds{After: trips[4].End.Before, Before: trips[4].End.Before}},
		{Start: Bounds{After: trips[5].End.After, Before: trips[5].End.After.Add(time.Minute)}, End: Bounds{After: trips[5].End.After.Add(time.Hour), Before: trips[5].End.After.Add(time.Hour)}},
	}
	// 80 kWh/100 km over 12 km: a wrong reading; over 3 km, a cold start, kept.
	trips[6].DistanceKm, trips[6].EnergyKWh = Some(12.0, time.Time{}), Some(9.6, time.Time{})
	trips[7].DistanceKm, trips[7].EnergyKWh = Some(3.0, time.Time{}), Some(2.4, time.Time{})
	// A trip that gained energy (a long descent) is no outlier below 10 km either.
	trips[8].DistanceKm, trips[8].EnergyKWh = Some(4.0, time.Time{}), Some(-0.2, time.Time{})
	got := ExplainConsumption(trips, charges, fitWindow, january, p)
	want := FactorsLeftOut{Reconstructed: 1, Imported: 1, EnergyUnknown: 1, Short: 1, Charged: 1, Outlier: 1}
	if got.LeftOut != want || got.FitTrips != 294 {
		t.Errorf("left out %+v, %d trips; want %+v", got.LeftOut, got.FitTrips, want)
	}
	// A trip outside the fit's window counts in the period only, never in left_out.
	early := Interval{From: factorsT0.AddDate(-2, 0, 0), To: factorsT0}
	old := synthetic(300, 9)
	for i := range old {
		shift := func(b Bounds) Bounds {
			return Bounds{After: b.After.AddDate(-2, 0, 0), Before: b.Before.AddDate(-2, 0, 0)}
		}
		old[i].Start, old[i].End = shift(old[i].Start), shift(old[i].End)
		old[i].Reconstructed = i == 0
	}
	got = ExplainConsumption(append(old, trips...), charges, fitWindow, early, p)
	if got.LeftOut != want || got.PeriodTripsTotal != 300 || got.PeriodTrips != 299 {
		t.Errorf("left out %+v, period %d of %d", got.LeftOut, got.PeriodTrips, got.PeriodTripsTotal)
	}
}

func TestTripSpeed(t *testing.T) {
	p := DefaultFactorParams()
	at := factorsT0
	trip := func(startBefore, endAfter, endBefore time.Duration, km float64) Trip {
		return Trip{
			Start:      Bounds{After: at, Before: at.Add(startBefore)},
			End:        Bounds{After: at.Add(endAfter), Before: at.Add(endBefore)},
			DistanceKm: Some(km, time.Time{}), EnergyKWh: Some(km*0.15, time.Time{}),
		}
	}
	for _, tt := range []struct {
		name string
		trip Trip
		want Value[float64]
	}{
		{"exact", trip(0, 30*time.Minute, 30*time.Minute, 20), Some(40.0, time.Time{})},
		// Within [25, 35] minutes: its middle.
		{"bounded", trip(5*time.Minute, 30*time.Minute, 35*time.Minute, 15), Some(30.0, time.Time{})},
		{"bounds too far apart", trip(10*time.Minute, 20*time.Minute, 40*time.Minute, 15), Value[float64]{}},
		{"slower than walking", trip(0, 2*time.Hour, 2*time.Hour, 8), Value[float64]{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ft, ok := p.usable(tt.trip, nil, &FactorsLeftOut{})
			if !ok || ft.speed.OK != tt.want.OK || math.Abs(ft.speed.V-tt.want.V) > 1e-9 {
				t.Errorf("speed %+v, want %+v", ft.speed, tt.want)
			}
		})
	}
}

func TestFitWLS(t *testing.T) {
	// y = 1 + 2x exactly: the coefficients, and no uncertainty.
	x := [][]float64{{1, 0}, {1, 1}, {1, 2}, {1, 3}}
	m, ok := fitWLS(x, []float64{1, 3, 5, 7}, []float64{1, 2, 1, 2})
	if !ok || math.Abs(m.coef[0]-1) > 1e-12 || math.Abs(m.coef[1]-2) > 1e-12 || math.Abs(m.cov[1][1]) > 1e-20 {
		t.Errorf("%+v", m)
	}
	// A column constant beside the first: no fit.
	if _, ok := fitWLS([][]float64{{1, 2}, {1, 2}, {1, 2}}, []float64{1, 2, 3}, []float64{1, 1, 1}); ok {
		t.Error("a singular fit")
	}
}
