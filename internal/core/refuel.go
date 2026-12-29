package core

import (
	"math"
	"slices"
	"time"
)

// Refuel is fuel put in the tank, derived from the rise of its level between two readings.
//
// The level tells that there was one, not where: a gauge read right after a refuel may
// still tell the level before it, and tell the new one only at the end of the next drive
// (seen on an XC90: 14.0 l at the engine's start, 65.6 l 110 km further). The range on
// the fuel does not wait: it jumped at the first start after each refuel seen, and tells at
// which stop the tank was filled.
type Refuel struct {
	// DetectedAt is the time of the first reading of the higher level. It identifies the
	// refuel for a given vehicle.
	DetectedAt time.Time
	// Filled bounds when the tank was filled: the two readings the range on the fuel jumped
	// between, those of every jump when there was more than one, else those the level rose
	// between.
	Filled  Bounds
	Sources []string // as a trip's

	// LevelBeforeL and LevelAfterL are the tank's levels on both sides of the rise, in
	// litres. BurnedL is what the vehicle burned between the two, from its trip meter:
	// unknown when the meter does not tell it.
	LevelBeforeL, LevelAfterL float64
	BurnedL                   Value[float64]
	// Position is where the tank was filled: absent when the vehicle drove between the
	// two bounds, nothing telling at which stop it was. OdometerKm is the odometer then.
	Position   Value[Position]
	OdometerKm Value[float64]
}

// Litres estimates what was put in: the rise of the level, and what was burned meanwhile
// when it is known. Good to a litre or two, as the gauge is.
func (r Refuel) Litres() float64 { return r.LevelAfterL - r.LevelBeforeL + r.BurnedL.V }

// Dated is the instant that dates the refuel (the package's Dated).
func (r Refuel) Dated() time.Time { return Dated(r.Filled) }

// refueled reports whether the level rose from before to after by a refuel.
func (p Params) refueled(before, after Value[float64]) bool {
	return before.OK && after.OK && after.V-before.V >= p.MinRefuelL
}

// told is a value of a response, with when the vehicle dated it and when it was fetched.
type told[T any] struct {
	v       T
	at, row time.Time
}

// stamp returns when the vehicle dated v, else when the response holding it was fetched.
func stamp[T any](v Value[T], row time.Time, p Params) time.Time {
	if p.VehicleTimestamps && !v.At.IsZero() {
		return v.At
	}
	return row
}

// fuelUse is what a response tells of the fuel: the range left on it, the distance of the
// trip meter, and what was burned over it.
type fuelUse struct {
	rangeKm, meterKm, burnedL Value[float64]
	// odometerKm and position are the vehicle's where the trip meter was last told
	// (withPlaces), and driving that it has left since, on a drive the trip meter does not
	// tell yet.
	odometerKm Value[float64]
	position   Value[Position]
	driving    bool
}

func fuelUseOf(pt point, p Params) told[fuelUse] {
	s := pt.snap
	at := stamp(s.TripMeterKm, pt.row, p)
	if !s.TripMeterKm.OK {
		at = stamp(s.FuelRangeKm, pt.row, p)
	}
	return told[fuelUse]{v: fuelUse{rangeKm: s.FuelRangeKm, meterKm: s.TripMeterKm, burnedL: s.meterFuel()}, at: at, row: pt.row}
}

// meterFuel is the fuel burned since the trip meter started from zero, in litres: its
// distance times its average. The average has one decimal, so that the litres are good to
// 0.05 l per 100 km of the meter.
func (s Snapshot) meterFuel() Value[float64] {
	if !s.TripMeterKm.OK || !s.ConsumptionLPer100km.OK {
		return Value[float64]{}
	}
	return Value[float64]{V: s.TripMeterKm.V * s.ConsumptionLPer100km.V / 100, OK: true}
}

// fresh reports whether pt is a response fetched, not one read again unchanged, that
// covers f.
func (pt point) fresh(f Field) bool { return !pt.confirm && pt.snap.Covers&f != 0 }

// tank reports whether pt tells the level of a tank, st being the readings up to it. An
// electric car may answer one all the same.
func (pt point) tank(st *state) bool {
	return pt.snap.Covers&FieldFuel != 0 && pt.snap.FuelL.OK && !st.snap.BatteryElectric()
}

// again reports whether pt tells level once more, not a later one: the same response read
// again, or another that repeats the level under the date it had.
func (pt point) again(level Value[float64]) bool {
	l := pt.snap.FuelL
	return level.OK && (pt.confirm || !l.At.IsZero() && l.At.Equal(level.At) && l.V == level.V)
}

// fuelTracker is what a derivation must know of the fuel to resume from a cursor: like the
// detector's other trackers, it depends on the readings only.
type fuelTracker struct {
	level Value[float64]
	// read is when level was first read, seen when it last was.
	read, seen time.Time
	// last and previous are the FetchedAt of the latest two responses with a trip meter, and
	// lastAt the latest date the vehicle gave one. from is previous as it stood when the
	// level was first read: the next refuel rests on nothing older (refuelAt).
	last, previous, from time.Time
	lastAt               time.Time
	// awaited is the vehicle's date of a level risen by a refuel, less MaxUploadSpan, while
	// no trip meter as recent is read, until until.
	awaited, until time.Time
}

func (f *fuelTracker) observe(pt point, st *state, p Params) {
	if pt.fresh(FieldFuelUse) {
		f.previous, f.last = f.last, pt.row
		f.lastAt = later(f.lastAt, fuelUseOf(pt, p).at)
	}
	if pt.tank(st) {
		if pt.at.Sub(f.seen) <= p.MaxLevelAge && p.refueled(f.level, pt.snap.FuelL) {
			f.awaited, f.until = stamp(pt.snap.FuelL, pt.row, p).Add(-p.MaxUploadSpan), pt.at.Add(p.SettleRefuel)
		}
		if !pt.again(f.level) || pt.at.Sub(f.read) > p.MaxLevelAge {
			f.level, f.read, f.from = pt.snap.FuelL, pt.at, earliestSet(f.previous, f.last)
		}
		f.seen = pt.at
	}
	if pt.at.Sub(f.seen) > p.MaxLevelAge {
		f.level, f.from = Value[float64]{}, time.Time{}
	}
	if !f.lastAt.Before(f.awaited) || !pt.at.Before(f.until) {
		f.awaited = time.Time{}
	}
}

// refuels finds the refuels ps reveals after settled. It reads the points apart from the
// trips' and the charges' machines: they depend on no refuel, nor a refuel on them.
func refuels(ps []point, settled time.Time, p Params) []Refuel {
	var uses []told[fuelUse]
	var positions []told[Position]
	var odometers []told[float64]
	for _, pt := range ps {
		if pt.fresh(FieldFuelUse) {
			uses = append(uses, fuelUseOf(pt, p))
		}
		if v := pt.snap.Position; pt.fresh(FieldPosition) && v.OK {
			positions = append(positions, told[Position]{v.V, stamp(v, pt.row, p), pt.row})
		}
		if v := pt.snap.OdometerKm; pt.fresh(FieldOdometer) && v.OK {
			odometers = append(odometers, told[float64]{v.V, stamp(v, pt.row, p), pt.row})
		}
	}

	var out []Refuel
	var st state
	var low lowLevel
	read := 0 // how many of uses were fetched so far
	for _, pt := range ps {
		st.apply(pt)
		if pt.fresh(FieldFuelUse) {
			read++
		}
		if !pt.tank(&st) {
			continue
		}
		if pt.at.After(settled) && pt.at.Sub(low.seen) <= p.MaxLevelAge && p.refueled(low.level, pt.snap.FuelL) {
			until := settledBy(pt, uses, p)
			r, stood := refuelAt(pt, low, fetchedBy(uses, until), fetchedBy(odometers, until), fetchedBy(positions, until), p)
			// The vehicle may date a level before what was read earlier.
			r.Filled.After = earlier(r.Filled.After, earlier(r.Filled.Before, r.DetectedAt))
			by := r.Filled.Before // when it was filled at the latest, or drove off
			if !stood.IsZero() {
				by = earlier(by, stood.Add(p.MaxUploadSpan))
			}
			if at, ok := latestTold(fetchedBy(positions, until), by); ok && !stood.IsZero() &&
				!at.at.Before(r.Filled.After.Add(-p.MaxUploadSpan)) {
				r.Position = Some(at.v, at.at)
			}
			if o, ok := latestTold(fetchedBy(odometers, until), by); ok {
				r.OdometerKm = Some(o.v, o.at)
			}
			// As an event's, from the reading that revealed it (sourcesIn).
			r.Sources = sourcesIn(ps, pt.at, pt.at)
			out = append(out, r)
		}
		if !pt.again(low.level) || pt.at.Sub(low.read) > p.MaxLevelAge {
			low = lowLevel{level: pt.snap.FuelL, row: pt.row, read: pt.at, use: read - 1}
		}
		low.seen = pt.at
	}
	return out
}

// lowLevel is the tank's level as last read, at seen: the FetchedAt of its record, when it
// was first read, and the latest fuel use fetched by then, by its index; -1 before any. Not
// by seen: the vehicle may drive long after a refuel, its trip meter read more than once,
// before it tells another level.
type lowLevel struct {
	level           Value[float64]
	row, read, seen time.Time
	use             int
}

// settledBy returns until when what is read bears on the refuel high reveals: the first
// fuel use as recent as the new level, SettleRefuel at most. Nothing read later changes
// the refuel, so that a rebuild finds what the collector did.
func settledBy(high point, uses []told[fuelUse], p Params) time.Time {
	end := high.at.Add(p.SettleRefuel)
	highAt := stamp(high.snap.FuelL, high.row, p).Add(-p.MaxUploadSpan)
	for _, u := range uses {
		if !u.at.Before(highAt) {
			if u.row.Before(end) {
				return later(high.at, u.row)
			}
			break
		}
	}
	return end.Add(-1)
}

// refuelAt describes the refuel that high reveals, the tank's level read before it being
// low, from the fuel uses, the odometers and the positions. stood is until when the vehicle
// stayed where it was filled (stoodUntil): zero when it drove between the bounds, or may
// have.
//
// The old level may be told late, read after the refuel already: the refuel happened
// after the use before the one read with it.
func refuelAt(high point, low lowLevel, uses []told[fuelUse], odometers []told[float64], positions []told[Position], p Params) (r Refuel, stood time.Time) {
	lowAt, highAt := stamp(low.level, low.row, p), stamp(high.snap.FuelL, high.row, p)
	r = Refuel{
		DetectedAt: high.at, Filled: Bounds{After: lowAt, Before: highAt},
		LevelBeforeL: low.level.V, LevelAfterL: high.snap.FuelL.V,
	}
	if low.use < 0 {
		return r, time.Time{}
	}
	first := max(0, low.use-1)
	from := low.use - first
	uses = withPlaces(uses[first:], odometers, positions, p)
	last := 0 // the latest use of an upload no later than the new level's
	for last+1 < len(uses) && !uses[last+1].at.After(highAt.Add(p.MaxUploadSpan)) {
		last++
	}
	r.Filled.After = uses[0].at
	stood = stoodUntil(uses[:last+1], false, p)
	jump := p.MinRangePerL * (r.LevelAfterL - r.LevelBeforeL)
	jumped := -1 // the use before the first jump
	for i := 1; i < len(uses) && uses[i-1].at.Before(highAt.Add(-p.MaxUploadSpan)); i++ {
		a, b := uses[i-1], uses[i]
		if rise := diff(b.v.rangeKm, a.v.rangeKm); rise.OK && rise.V >= jump {
			if jumped < 0 {
				jumped = i - 1
			}
			// After another jump, nothing tells which was the refuel's: it was filled at
			// either, and its place is known only if the vehicle never drove between.
			r.Filled = Bounds{After: uses[jumped].at, Before: earlier(b.at, highAt)}
			stood = stoodUntil(uses[jumped:i+1], true, p)
		}
	}

	// What was burned counts from the latest use of an upload no later than the old level's.
	for from < last && !uses[from+1].at.After(lowAt.Add(p.MaxUploadSpan)) {
		from++
	}
	r.BurnedL = burned(uses[min(from, last):last+1], p)
	return r, stood
}

// withPlaces returns uses with the odometer and the position of the upload of each, when
// they were read. A trip meter that has not changed tells that no drive ended since: where
// the odometer moved all the same, or the position when no odometer tells, one is in
// progress, and both stay those of the trip meter. Unless the odometer moved by all the
// meter holds, which is another drive of the same distance.
func withPlaces(uses []told[fuelUse], odometers []told[float64], positions []told[Position], p Params) []told[fuelUse] {
	uses = slices.Clone(uses)
	for i, u := range uses {
		uses[i].v.odometerKm = toldWith(odometers, u.at.Add(p.MaxUploadSpan), 2*p.MaxUploadSpan)
		uses[i].v.position = toldWith(positions, u.at, p.MaxUploadSpan) // where it is later may be driven to
		if i == 0 {
			continue
		}
		a, b := uses[i-1].v, &uses[i].v
		if gained := diff(b.meterKm, a.meterKm); !gained.OK || gained.V != 0 {
			continue
		}
		drove := diff(b.odometerKm, a.odometerKm)
		if drove.OK && math.Abs(drove.V-b.meterKm.V) <= p.MaxMeterGapKm {
			continue
		}
		if !drove.OK && a.position.OK && b.position.OK {
			drove = known(distanceM(a.position.V, b.position.V) / 1000)
		}
		if drove.OK && drove.V > p.MaxMeterGapKm {
			b.odometerKm, b.position, b.driving = a.odometerKm, a.position, true
		}
	}
	return uses
}

// toldWith returns the latest value of vs the vehicle dated within span before t.
func toldWith[T any](vs []told[T], t time.Time, span time.Duration) Value[T] {
	if v, ok := latestTold(vs, t); ok && !v.at.Before(t.Add(-span)) {
		return known(v.v)
	}
	return Value[T]{}
}

// stoodUntil returns the latest of consecutive uses the vehicle had not driven by, by its
// trip meter and, when it was read, its odometer: a meter that started again may tell too
// little. Zero when it drove, or may have. On a drive in progress, it may have been filled
// before or on the way: jumped tells that the range rose by the last of uses, and that a
// drive in progress only then began at the refuel.
func stoodUntil(uses []told[fuelUse], jumped bool, p Params) time.Time {
	last := len(uses) - 1
	meter := counted(uses, func(u fuelUse) Value[float64] { return u.meterKm }, p)
	if !meter.OK || meter.V > p.MaxRefuelMoveKm {
		return time.Time{}
	}
	if odometer := diff(uses[last].v.odometerKm, uses[0].v.odometerKm); odometer.OK && odometer.V > p.MaxRefuelMoveKm {
		return time.Time{}
	}
	switch i := slices.IndexFunc(uses, func(u told[fuelUse]) bool { return u.v.driving }); {
	case i < 0:
		return uses[last].at
	case i == last && jumped:
		return uses[last-1].at
	}
	return time.Time{}
}

// burned sums the fuel burned over consecutive uses: unknown on a drive in progress, which
// the trip meter does not tell yet. The rounding of the average may take a little of it
// back between two uses: never below zero.
func burned(uses []told[fuelUse], p Params) Value[float64] {
	if uses[len(uses)-1].v.driving {
		return Value[float64]{}
	}
	b := counted(uses, func(u fuelUse) Value[float64] { return u.burnedL }, p)
	b.V = max(0, b.V)
	return b
}

// counted sums what a figure of the trip meter counted over consecutive uses. Between two,
// the meter went on, or it started again from zero and all it holds was counted since: the
// odometer tells which, and what was counted is unknown when it fits neither. A meter that
// gained more than the odometer went on: the odometer moves during a drive, which the meter
// tells at its end. Without an odometer, a meter lower than before started again. Unknown
// too with one use, or one that does not tell the meter.
func counted(uses []told[fuelUse], of func(fuelUse) Value[float64], p Params) Value[float64] {
	if len(uses) < 2 {
		return Value[float64]{}
	}
	sum := 0.0
	for i := 1; i < len(uses); i++ {
		a, b := uses[i-1].v, uses[i].v
		if !a.meterKm.OK || !b.meterKm.OK || !of(a).OK || !of(b).OK {
			return Value[float64]{}
		}
		gained := b.meterKm.V - a.meterKm.V
		wentOn, again := gained >= 0, gained < 0
		if drove := diff(b.odometerKm, a.odometerKm); drove.OK {
			wentOn = wentOn && drove.V-gained <= p.MaxMeterGapKm
			again = math.Abs(drove.V-b.meterKm.V) <= p.MaxMeterGapKm
		}
		switch {
		case wentOn:
			sum += of(b).V - of(a).V
		case again:
			sum += of(b).V
		default:
			return Value[float64]{}
		}
	}
	return Value[float64]{V: sum, OK: true}
}

// fetchedBy returns the values of vs, in the order they were fetched, fetched by t.
func fetchedBy[T any](vs []told[T], t time.Time) []told[T] {
	n := len(vs)
	for n > 0 && vs[n-1].row.After(t) {
		n--
	}
	return vs[:n]
}

// latestTold returns the latest value of vs the vehicle dated no later than t.
func latestTold[T any](vs []told[T], t time.Time) (told[T], bool) {
	var best told[T]
	ok := false
	for _, v := range vs {
		if !v.at.After(t) && (!ok || !v.at.Before(best.at)) {
			best, ok = v, true
		}
	}
	return best, ok
}
