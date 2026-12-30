package core

import "math"

// Fuel is what an engine burned over a trip.
type Fuel struct {
	Litres float64
	// ErrorL bounds what the rounding of the vehicle's figures makes of Litres, either way.
	ErrorL float64
}

// fuelMeter is the vehicle's trip meter: the distance since it last started from zero, and
// the fuel burned over it.
type fuelMeter struct{ km, litres Value[float64] }

func fuelMeterOf(s Snapshot) fuelMeter {
	if s.BatteryElectric() { // it may tell an average of zero all the same
		return fuelMeter{}
	}
	return fuelMeter{s.TripMeterKm, s.meterFuel()}
}

// tripFuel is the fuel burned over a trip of distance, its meter read before and after it:
// what the meter gained, or all it holds when it started again from zero with the trip.
// The odometer tells which, and that the two readings bound this trip and no other: with
// neither, the fuel is unknown. So it is when the meter holds less fuel than before by more
// than its rounding explains, unless all of it fits the distance.
func tripFuel(before, after fuelMeter, distance Value[float64], p Params) Value[Fuel] {
	if !distance.OK || !after.km.OK || !after.litres.OK {
		return Value[Fuel]{}
	}
	best := Value[Fuel]{}
	gap := p.MaxMeterGapKm
	try := func(from fuelMeter) {
		g := math.Abs(after.km.V - from.km.V - distance.V)
		burned := after.litres.V - from.litres.V
		errorL := averageStepL / 2 * (after.km.V + from.km.V) / 100
		// A meter that went on never loses fuel, but for what its rounding takes back.
		if g > gap || burned < -errorL {
			return
		}
		best, gap = known(Fuel{Litres: max(0, burned), ErrorL: errorL}), g
	}
	try(fuelMeter{})
	if before.km.OK && before.litres.OK {
		try(before)
	}
	return best
}

// averageStepL is the step of the average consumption the vehicle tells, in l/100 km.
const averageStepL = 0.1

// electricL is the most a trip's fuel, and its error, may be for the trip to have been
// driven on the battery alone: what the rounding of the meter makes of nothing.
const electricL = 0.1

// Electric tells that the engine did not run, as far as the vehicle's figures tell: the
// energy taken from the battery is then all the trip used.
func (f Fuel) Electric() bool { return f.Litres <= electricL && f.ErrorL <= electricL }

// FuelStats sums the fuel of trips. It covers the known values only.
type FuelStats struct {
	Litres  float64
	Unknown int // trips whose fuel is unknown
	// LPer100km is an average: unknown without a trip whose fuel and positive distance are
	// both known.
	LPer100km Value[float64]
	// Electric are the trips driven on the battery alone (Fuel.Electric).
	Electric ElectricStats
}

// ElectricStats are the trips of a plug-in hybrid whose engine did not run: those whose
// energy tells a consumption.
type ElectricStats struct {
	Count      int
	DistanceKm float64
	// KWhPer100km is an average, as TripStats.ConsumptionKWhPer100km.
	KWhPer100km Value[float64]
}

// fuelAcc accumulates what the averages of a FuelStats rest on.
type fuelAcc struct{ litres, km, electricKWh, electricKm float64 }

func (a *fuelAcc) trip(s *FuelStats, t Trip) {
	if !t.Fuel.OK {
		s.Unknown++
		return
	}
	s.Litres += t.Fuel.V.Litres
	moved := t.DistanceKm.OK && t.DistanceKm.V > 0
	if moved {
		a.litres += t.Fuel.V.Litres
		a.km += t.DistanceKm.V
	}
	if !t.Fuel.V.Electric() {
		return
	}
	s.Electric.Count++
	s.Electric.DistanceKm += t.DistanceKm.V // zero when unknown
	if moved && t.EnergyKWh.OK {
		a.electricKWh += t.EnergyKWh.V
		a.electricKm += t.DistanceKm.V
	}
}

func (a *fuelAcc) averages(s *FuelStats) {
	if a.km > 0 {
		s.LPer100km = known(a.litres * 100 / a.km)
	}
	if a.electricKm > 0 {
		s.Electric.KWhPer100km = known(a.electricKWh * 100 / a.electricKm)
	}
}
