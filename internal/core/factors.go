package core

import (
	"math"
	"slices"
	"time"
)

// What weighed on a vehicle's consumption over a period, factor by factor: a weighted
// least squares fit of its observed trips' consumption (kWh/100 km) on the conditions
// each tells, then the period's conditions against the vehicle's usual ones. Computed on
// each read from the trips, nothing stored.
//
// The model: a trip's energy is a fixed cost (warming the cabin and the battery) plus a
// cost per kilometre that depends on the speed and the outside temperature. Over its
// distance d, its consumption is linear in
//
//	1/d (the fixed cost: trip length), v² (speed), max(0, 15 − T) (cold), max(0, T − 25) (heat)
//
// each weighted by d: the state of charge reads by whole points, so a short trip's
// consumption is noisy, and the period's consumption is itself over its distance. A
// factor's contribution to a period is its coefficient times the period's mean of its
// term less the vehicle's usual one (the fit's, both by distance); the vehicle's usual
// consumption plus every contribution plus the rest (what the factors do not tell:
// driving, load, wind, climbs) is the period's consumption, exactly.

// Factor is a condition whose weight on the consumption is told apart.
type Factor string

// The factors, in the order they are listed.
const (
	FactorCold       Factor = "cold"
	FactorHeat       Factor = "heat"
	FactorTripLength Factor = "trip_length"
	FactorSpeed      Factor = "speed"
)

// Factors lists the factors in their order.
var Factors = []Factor{FactorCold, FactorHeat, FactorTripLength, FactorSpeed}

// FactorStatus says whether a factor's weight could be told.
type FactorStatus string

// The statuses of a factor. FactorOK: its weight is told. FactorNotTold: the vehicle
// does not tell what the factor rests on (the outside temperature, for most makes).
// FactorNotEnoughVariety: its trips do not vary enough in it (a vehicle that has seen no
// cold yet).
const (
	FactorOK               FactorStatus = "ok"
	FactorNotTold          FactorStatus = "not_told"
	FactorNotEnoughVariety FactorStatus = "not_enough_variety"
)

// FactorsStatus says whether the period's consumption could be explained.
type FactorsStatus string

// The statuses of an explanation. FactorsNotEnoughTrips: the fit has fewer usable trips
// than MinTrips. FactorsNotEnoughTripsInPeriod: the period has fewer usable trips, or
// kilometres, than it needs for its consumption to mean something.
const (
	FactorsOK                     FactorsStatus = "ok"
	FactorsNotEnoughTrips         FactorsStatus = "not_enough_trips"
	FactorsNotEnoughTripsInPeriod FactorsStatus = "not_enough_trips_in_period"
)

// FactorParams are the thresholds of the fit.
type FactorParams struct {
	// Window is how far before the period's end the fit reads: it follows the battery's
	// ageing and a change of tyres.
	Window time.Duration
	// MinTrips is the fit's least number of usable trips.
	MinTrips int
	// MinDistanceKm: shorter, a trip's consumption is the state of charge's rounding.
	MinDistanceKm float64
	// From BoundedFromKm, a trip whose consumption is outside [MinKWhPer100km,
	// MaxKWhPer100km] is a wrong reading; a shorter one may be that far for real (a cold
	// start), and is kept.
	BoundedFromKm                  float64
	MinKWhPer100km, MaxKWhPer100km float64
	// A trip's speed is unknown when its duration's bounds are further apart than
	// MaxDurationRatio, or below MinSpeedKmh (a trip that waited, engine on).
	MaxDurationRatio float64
	MinSpeedKmh      float64
	// The hinges of the temperature: neutral between them.
	ColdBelowC, HeatAboveC float64
	// MinTold is the share of the fit's trips that must tell the outside temperature for
	// it to be a factor.
	MinTold float64
	// A factor needs MinSide trips on each side: with and without cold (or heat), shorter
	// than ShortKm and longer than LongKm; the speed an interquartile range of
	// MinSpeedIQRKmh.
	MinSide         int
	ShortKm, LongKm float64
	MinSpeedIQRKmh  float64
	// A period needs PeriodMinTrips usable trips over PeriodMinKm: fewer, the rest grows as
	// large as the factors.
	PeriodMinTrips int
	PeriodMinKm    float64
	// Z is the normal quantile of the intervals: 1.645 for 90 %.
	Z float64
}

// DefaultFactorParams returns the thresholds Runsten uses.
func DefaultFactorParams() FactorParams {
	return FactorParams{
		Window:   730 * 24 * time.Hour, // 24 months
		MinTrips: 100, MinDistanceKm: 2,
		BoundedFromKm: 10, MinKWhPer100km: 3, MaxKWhPer100km: 60,
		MaxDurationRatio: 1.5, MinSpeedKmh: 5,
		ColdBelowC: 15, HeatAboveC: 25, MinTold: 0.8,
		MinSide: 20, ShortKm: 10, LongKm: 20, MinSpeedIQRKmh: 15,
		PeriodMinTrips: 10, PeriodMinKm: 100,
		Z: 1.645,
	}
}

// FactorsLeftOut counts the trips of the fit's window it left out, by reason, each in the
// first that applies.
type FactorsLeftOut struct {
	Reconstructed int // never seen: no duration, no temperature, maybe several trips
	Imported      int // another application's energy, another estimator
	// EnergyUnknown: its energy or its distance unknown, or no distance.
	EnergyUnknown int
	Short         int // below MinDistanceKm
	// Charged: a charge in the middle of it, its energy not the drive's.
	Charged int
	Outlier int // its consumption out of bounds, from BoundedFromKm
	// TemperatureUnknown: the temperature is a factor, and it did not tell it.
	TemperatureUnknown int
}

// FactorWeight is a factor's weight on the period's consumption, in kWh/100 km.
type FactorWeight struct {
	Factor Factor
	Status FactorStatus
	// Effect, within [Low, High] at the interval's level; unknown unless the factor and
	// the period are OK. Significant: the interval leaves out zero.
	Effect, Low, High Value[float64]
	Significant       bool
	// PeriodMean and UsualMean are the factor's condition over the period's trips and the
	// fit's, by distance: the mean outside temperature (°C), the mean trip length (km, its
	// harmonic mean by distance), the mean speed of the trips that tell it (km/h).
	PeriodMean, UsualMean Value[float64]
}

// FactorSum is the weight of two factors together, its interval from their joint
// uncertainty: the trip length and the speed move together (short trips are slow), and
// one may offset the other.
type FactorSum struct {
	Effect, Low, High float64
	Significant       bool
	// Offset: the two weigh in opposite directions.
	Offset bool
}

// ConsumptionFactors is what weighed on the consumption of a period.
type ConsumptionFactors struct {
	Status   FactorsStatus
	FitTrips int // the usable trips of the fit's window
	LeftOut  FactorsLeftOut
	// PeriodTrips are the period's usable trips, over PeriodDistanceKm, out of
	// PeriodTripsTotal that started in it.
	PeriodTrips, PeriodTripsTotal int
	PeriodDistanceKm              float64
	// Usual is the vehicle's consumption in its usual conditions (the fit's, by
	// distance), Actual the period's over its usable trips, Rest what the factors do not
	// tell: Usual + Σ effects + Rest = Actual. Unknown unless Status is OK.
	Usual, Actual, Rest Value[float64]
	Factors             []FactorWeight // every factor, in Factors' order
	// LengthAndSpeed is the trip length and the speed together, when both are OK.
	LengthAndSpeed Value[FactorSum]
}

// factorTrip is a usable trip: its consumption and what the factors read of it.
type factorTrip struct {
	km, c float64
	speed Value[float64] // km/h
	tempC Value[float64]
}

// ExplainConsumption tells what weighed on the consumption of the trips that started in
// period, against the vehicle's usual conditions: those of its trips that started in fit.
// trips and charges are the vehicle's over both, in any order.
func ExplainConsumption(trips []Trip, charges []Charge, fit, period Interval, p FactorParams) ConsumptionFactors {
	out := ConsumptionFactors{Status: FactorsOK}
	var fitTrips, periodTrips []factorTrip
	for _, t := range trips {
		inFit := !t.Start.After.Before(fit.From) && t.Start.After.Before(fit.To)
		inPeriod := !t.Start.After.Before(period.From) && t.Start.After.Before(period.To)
		if inPeriod {
			out.PeriodTripsTotal++
		}
		if !inFit && !inPeriod {
			continue
		}
		var none FactorsLeftOut
		lo := &none
		if inFit {
			lo = &out.LeftOut
		}
		ft, ok := p.usable(t, charges, lo)
		if !ok {
			continue
		}
		if inFit {
			fitTrips = append(fitTrips, ft)
		}
		if inPeriod {
			periodTrips = append(periodTrips, ft)
		}
	}

	status := map[Factor]FactorStatus{FactorCold: FactorOK, FactorHeat: FactorOK, FactorTripLength: FactorOK, FactorSpeed: FactorOK}
	// The temperature is a factor when most trips tell it; then a trip that does not is
	// left out, else its unknown temperature would read as usual.
	told := 0
	for _, ft := range fitTrips {
		if ft.tempC.OK {
			told++
		}
	}
	if len(fitTrips) == 0 || float64(told) < p.MinTold*float64(len(fitTrips)) {
		status[FactorCold], status[FactorHeat] = FactorNotTold, FactorNotTold
	} else {
		out.LeftOut.TemperatureUnknown = len(fitTrips) - told
		fitTrips = withTemperature(fitTrips)
		periodTrips = withTemperature(periodTrips)
	}
	out.FitTrips = len(fitTrips)
	for _, ft := range periodTrips {
		out.PeriodDistanceKm += ft.km
	}
	out.PeriodTrips = len(periodTrips)

	p.variety(fitTrips, status)
	terms := factorTerms(fitTrips, p)
	var active []Factor
	for _, f := range Factors {
		if status[f] == FactorOK {
			active = append(active, f)
		}
	}
	for _, f := range Factors {
		w := FactorWeight{Factor: f, Status: status[f]}
		if status[f] != FactorNotTold {
			w.UsualMean, w.PeriodMean = displayMean(f, fitTrips), displayMean(f, periodTrips)
		}
		out.Factors = append(out.Factors, w)
	}

	switch {
	case len(fitTrips) < p.MinTrips:
		out.Status = FactorsNotEnoughTrips
		return out
	case len(periodTrips) < p.PeriodMinTrips || out.PeriodDistanceKm < p.PeriodMinKm:
		out.Status = FactorsNotEnoughTripsInPeriod
		return out
	}

	// Each term centred on its usual value: the constant is then the usual consumption,
	// and the system well conditioned whatever the terms' scales (v² is thousands).
	usual := make([]float64, len(active))
	var sumKm float64
	for _, ft := range fitTrips {
		sumKm += ft.km
	}
	for i, f := range active {
		for _, ft := range fitTrips {
			usual[i] += ft.km * terms(f, ft) / sumKm
		}
	}
	row := func(ft factorTrip) []float64 {
		r := []float64{1}
		for i, f := range active {
			r = append(r, terms(f, ft)-usual[i])
		}
		return r
	}
	x := make([][]float64, len(fitTrips))
	y := make([]float64, len(fitTrips))
	w := make([]float64, len(fitTrips))
	for i, ft := range fitTrips {
		x[i], y[i], w[i] = row(ft), ft.c, ft.km
	}
	m, ok := fitWLS(x, y, w)
	if !ok {
		// The variety's gates make it rare: the factors then all fall.
		for i := range out.Factors {
			if out.Factors[i].Status == FactorOK {
				out.Factors[i].Status = FactorNotEnoughVariety
			}
		}
		active = nil
		m = wls{coef: []float64{weightedMean(fitTrips, func(ft factorTrip) float64 { return ft.c })}}
	}

	// The period's mean of each term less its usual one: a contribution's gradient.
	g := make([]float64, len(active))
	for i, f := range active {
		g[i] = weightedMean(periodTrips, func(ft factorTrip) float64 { return terms(f, ft) }) - usual[i]
	}
	actual := weightedMean(periodTrips, func(ft factorTrip) float64 { return ft.c })
	rest := actual - m.coef[0]
	effects := map[Factor]int{}
	for i, f := range active {
		effects[f] = i
		e := m.coef[i+1] * g[i]
		se := math.Abs(g[i]) * math.Sqrt(m.cov[i+1][i+1])
		rest -= e
		k := slices.Index(Factors, f)
		out.Factors[k].Effect = Value[float64]{V: e, OK: true}
		out.Factors[k].Low = Value[float64]{V: e - p.Z*se, OK: true}
		out.Factors[k].High = Value[float64]{V: e + p.Z*se, OK: true}
		out.Factors[k].Significant = math.Abs(e) > p.Z*se
	}
	il, okL := effects[FactorTripLength]
	is, okS := effects[FactorSpeed]
	if okL && okS {
		gl := make([]float64, len(active)+1)
		gl[il+1], gl[is+1] = g[il], g[is]
		el, es := m.coef[il+1]*g[il], m.coef[is+1]*g[is]
		e, se := el+es, math.Sqrt(quadForm(m.cov, gl))
		out.LengthAndSpeed = Value[FactorSum]{V: FactorSum{
			Effect: e, Low: e - p.Z*se, High: e + p.Z*se, Significant: math.Abs(e) > p.Z*se, Offset: el*es < 0,
		}, OK: true}
	}
	out.Usual = Value[float64]{V: m.coef[0], OK: true}
	out.Actual = Value[float64]{V: actual, OK: true}
	out.Rest = Value[float64]{V: rest, OK: true}
	return out
}

// usable reads a trip the fit may use, or counts why not in lo.
func (p FactorParams) usable(t Trip, charges []Charge, lo *FactorsLeftOut) (factorTrip, bool) {
	switch {
	case t.Reconstructed:
		lo.Reconstructed++
		return factorTrip{}, false
	case t.Import.OK:
		lo.Imported++
		return factorTrip{}, false
	case !t.EnergyKWh.OK || !t.DistanceKm.OK || t.DistanceKm.V <= 0:
		lo.EnergyUnknown++
		return factorTrip{}, false
	case t.DistanceKm.V < p.MinDistanceKm:
		lo.Short++
		return factorTrip{}, false
	case chargedDuring(t, charges):
		lo.Charged++
		return factorTrip{}, false
	}
	ft := factorTrip{km: t.DistanceKm.V, c: 100 * t.EnergyKWh.V / t.DistanceKm.V, tempC: t.OutsideTempC}
	if ft.km >= p.BoundedFromKm && (ft.c < p.MinKWhPer100km || ft.c > p.MaxKWhPer100km) {
		lo.Outlier++
		return factorTrip{}, false
	}
	// Its duration lies within [End.After − Start.Before, End.Before − Start.After]: its
	// middle, when the bounds are close enough to say a speed.
	short, long := t.End.After.Sub(t.Start.Before), t.End.Before.Sub(t.Start.After)
	if short > 0 && float64(long) <= p.MaxDurationRatio*float64(short) {
		v := ft.km / ((short + long).Hours() / 2)
		if v >= p.MinSpeedKmh {
			ft.speed = Value[float64]{V: v, OK: true}
		}
	}
	return ft, true
}

// chargedDuring tells a charge in the middle of the trip: within its bounds, both ends.
// A charge before or after it ends or starts beyond them.
func chargedDuring(t Trip, charges []Charge) bool {
	for _, c := range charges {
		if !c.Start.After.Before(t.Start.After) && !c.End.Before.After(t.End.Before) {
			return true
		}
	}
	return false
}

func withTemperature(trips []factorTrip) []factorTrip {
	return slices.DeleteFunc(trips, func(ft factorTrip) bool { return !ft.tempC.OK })
}

// variety marks the factors its trips do not vary enough in.
func (p FactorParams) variety(trips []factorTrip, status map[Factor]FactorStatus) {
	sides := func(in func(factorTrip) bool, out func(factorTrip) bool) bool {
		a, b := 0, 0
		for _, ft := range trips {
			if in(ft) {
				a++
			}
			if out(ft) {
				b++
			}
		}
		return a >= p.MinSide && b >= p.MinSide
	}
	if status[FactorCold] == FactorOK &&
		!sides(func(ft factorTrip) bool { return ft.tempC.V < p.ColdBelowC }, func(ft factorTrip) bool { return ft.tempC.V >= p.ColdBelowC }) {
		status[FactorCold] = FactorNotEnoughVariety
	}
	if status[FactorHeat] == FactorOK &&
		!sides(func(ft factorTrip) bool { return ft.tempC.V > p.HeatAboveC }, func(ft factorTrip) bool { return ft.tempC.V <= p.HeatAboveC }) {
		status[FactorHeat] = FactorNotEnoughVariety
	}
	if !sides(func(ft factorTrip) bool { return ft.km < p.ShortKm }, func(ft factorTrip) bool { return ft.km > p.LongKm }) {
		status[FactorTripLength] = FactorNotEnoughVariety
	}
	var speeds []float64
	for _, ft := range trips {
		if ft.speed.OK {
			speeds = append(speeds, ft.speed.V)
		}
	}
	slices.Sort(speeds)
	if len(speeds) < 2*p.MinSide || quantile(speeds, 0.75)-quantile(speeds, 0.25) < p.MinSpeedIQRKmh {
		status[FactorSpeed] = FactorNotEnoughVariety
	}
}

// factorTerms returns each factor's term of a trip. A trip whose speed is unknown takes
// the usual v² of the fit's trips: it then weighs nothing either way.
func factorTerms(fit []factorTrip, p FactorParams) func(Factor, factorTrip) float64 {
	var v2, km float64
	for _, ft := range fit {
		if ft.speed.OK {
			v2 += ft.km * ft.speed.V * ft.speed.V
			km += ft.km
		}
	}
	if km > 0 {
		v2 /= km
	}
	return func(f Factor, ft factorTrip) float64 {
		switch f {
		case FactorCold:
			return math.Max(0, p.ColdBelowC-ft.tempC.V)
		case FactorHeat:
			return math.Max(0, ft.tempC.V-p.HeatAboveC)
		case FactorTripLength:
			return 1 / ft.km
		default: // FactorSpeed
			if ft.speed.OK {
				return ft.speed.V * ft.speed.V
			}
			return v2
		}
	}
}

// displayMean is a factor's condition over the trips, by distance, as FactorWeight says.
func displayMean(f Factor, trips []factorTrip) Value[float64] {
	var sum, km float64
	n := 0
	for _, ft := range trips {
		switch f {
		case FactorCold, FactorHeat:
			if !ft.tempC.OK {
				continue
			}
			sum += ft.km * ft.tempC.V
		case FactorTripLength:
			sum += 1 // Σ d·(1/d): the harmonic mean by distance is Σd / n
		case FactorSpeed:
			if !ft.speed.OK {
				continue
			}
			sum += ft.km * ft.speed.V
		}
		km += ft.km
		n++
	}
	switch {
	case n == 0:
		return Value[float64]{}
	case f == FactorTripLength:
		return Value[float64]{V: km / sum, OK: true}
	default:
		return Value[float64]{V: sum / km, OK: true}
	}
}

func weightedMean(trips []factorTrip, value func(factorTrip) float64) float64 {
	var sum, km float64
	for _, ft := range trips {
		sum += ft.km * value(ft)
		km += ft.km
	}
	return sum / km
}
