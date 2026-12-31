package core

import "time"

type tripPhase int

const (
	tripDriving tripPhase = iota // the engine was seen running
	tripEnding                   // over; later readings may still complete it
)

type tripBuilder struct {
	t     Trip
	phase tripPhase

	lastRunning time.Time      // last reading of a running engine
	runningOdo  Value[float64] // the odometer then
	// outOfReach is the first reading of the vehicle offline since lastRunning: zero
	// while it is read awake.
	outOfReach   time.Time
	stopAt       time.Time   // first reading showing the trip over
	endLimit     time.Time   // End.Before from polling alone
	hints        []time.Time // vehicle timestamps that may narrow End.Before
	departureRow time.Time   // FetchedAt of the departure position
	fuel         fuelMeter   // as last read before the trip
	arrived      bool
	run          energyRun
	// reachRun is the run as of outOfReach: the SoC read after it, the vehicle found not
	// to have moved, is a loss parked. outOfRun: the run is back to it and stopped
	// following the SoC at the trip's end, bounded out of reach (stop); it follows it
	// again if the trip resumes.
	reachRun energyRun
	outOfRun bool

	// First reading already charging below the previous level, if any.
	plugSoC, plugRange Value[float64]
}

// stepTrip runs the trip machine.
//
// Start: the engine is seen running, or the odometer rose between two readings (a
// reconstructed trip). End: the engine is seen stopped; the trip then waits
// SettleWindow for the readings that complete it, the arrival position first.
func (d *detector) stepTrip(p point, prev state) {
	s := d.st.snap
	engine := p.snap.Covers&FieldEngine != 0 && s.Engine.OK
	running := engine && s.Engine.V == EngineRunning

	tb := d.trip
	if tb != nil && tb.phase == tripEnding && !p.at.Before(tb.stopAt.Add(d.p.SettleWindow)) {
		d.finishTrip(&prev)
		if tb.t.Reconstructed && !tb.t.To.OK && d.p.VehicleTimestamps && prev.mayFreeze(FieldOdometer) {
			// A repeated distance may carry a newer timestamp. Match against
			// the upload that actually revealed the drive.
			if stamp := tb.hints[0]; !stamp.Before(tb.t.End.After) && !stamp.After(tb.endLimit) {
				d.awaitingArrival = stamp
			}
		}
		tb = nil
	}
	// Once the window closes, only the arrival can still change. Keep the
	// cursor before this trip until a matching position or the next movement.
	if !d.awaitingArrival.IsZero() {
		last := &d.res.Trips[len(d.res.Trips)-1]
		switch {
		case running || (p.snap.OdometerKm.OK && p.snap.OdometerKm.V != last.EndOdometerKm.V):
			d.awaitingArrival = time.Time{}
		case !p.confirm && p.snap.Position.OK && !p.snap.Position.At.Before(d.awaitingArrival):
			last.To = p.snap.Position
			d.awaitingArrival = time.Time{}
		}
	}
	switch {
	case tb == nil:
		if running {
			d.startTrip(p, prev)
			return
		}
		if p.snap.Covers&FieldOdometer != 0 && prev.snap.OdometerKm.OK && s.OdometerKm.OK &&
			s.OdometerKm.V-prev.snap.OdometerKm.V >= d.p.MinTripKm {
			d.reconstructTrip(p, prev)
		}
	case tb.phase == tripDriving:
		sleep := p.snap.Covers&FieldSleep != 0 && s.Sleep.OK
		switch {
		case running:
			tb.lastRunning, tb.runningOdo, tb.outOfReach = p.at, s.OdometerKm, time.Time{}
		case engine:
			tb.stop(d, p, d.outOfReachEnd(tb, p), s.Engine.At)
		case sleep && s.Sleep.V == Asleep:
			// A car asleep drives no more, whether or not it was read parked first.
			tb.stop(d, p, p.at, s.Sleep.At)
		case sleep && s.Sleep.V == Offline && tb.outOfReach.IsZero():
			tb.outOfReach, tb.reachRun = p.at, tb.run
		}
	case running:
		if tb.arrived || !d.p.ResumeBeforeArrival {
			d.finishTrip(&prev)
			d.startTrip(p, prev)
			return
		}
		d.resumeTrip(tb, p)
	case tb.t.Reconstructed && p.snap.Covers&FieldOdometer != 0 && prev.snap.OdometerKm.OK && s.OdometerKm.OK &&
		s.OdometerKm.V > prev.snap.OdometerKm.V:
		// The odometer rose again before the trip settled: it went on (a car pushing its
		// odometer on the way, without its engine, as a BMW), and ended after this reading
		// at the earliest. Its distance already ran to the last reading; its capacity is
		// the one of this reading, and a position read before it was on the way, no
		// arrival. It started before the rise that revealed it, its start bound the end
		// it had: the end it moves to may be a vehicle's timestamp after every reading of
		// the trip.
		if tb.t.Start.Before.IsZero() {
			tb.t.Start.Before = d.narrow(tb.endLimit, tb.t.End.After, tb.hints...)
		}
		tb.stopAt, tb.endLimit, tb.hints = p.at, p.at, []time.Time{s.OdometerKm.At}
		tb.t.Capacity = d.capacity()
		tb.t.To, tb.arrived, tb.departureRow = Value[Position]{}, false, prev.rowAt(FieldPosition)
	}
	if tb := d.trip; tb != nil && tb.phase == tripEnding {
		tb.checkArrival(&d.st, d.p.VehicleTimestamps, d.narrow(tb.endLimit, tb.t.End.After, tb.hints...))
	}
}

// stop ends the driving: over between the last reading of it running and limit, its
// end narrowed by hint, the vehicle's timestamp of what ended it. A limit before p (the
// vehicle read out of reach since, outOfReachEnd): the SoC read since is past the trip's
// end, a loss parked, and the trip's run goes back to where it was then and follows it
// no more.
func (tb *tripBuilder) stop(d *detector, p point, limit, hint time.Time) {
	tb.phase, tb.stopAt = tripEnding, p.at
	if limit.Before(p.at) {
		tb.run = tb.reachRun
		tb.outOfRun = !tb.run.frozen
		tb.run.frozen = true
	}
	tb.t.Capacity = d.capacity()
	tb.t.End.After, tb.endLimit = tb.lastRunning, limit
	tb.hints = []time.Time{hint}
}

// outOfReachEnd bounds the end of a trip read parked at p: by p, unless the vehicle was
// read offline since it was last read running and this reading tells the odometer where
// it was then. Out of reach on the way (no network), it may have driven on: the odometer
// tells whether it did. A car parked out of reach (a garage without a network) is read
// again only when it wakes, hours later, to charge.
func (d *detector) outOfReachEnd(tb *tripBuilder, p point) time.Time {
	s := d.st.snap
	if !tb.outOfReach.IsZero() && p.snap.Covers&FieldOdometer != 0 && s.OdometerKm.OK &&
		tb.runningOdo.OK && s.OdometerKm.V == tb.runningOdo.V {
		return tb.outOfReach
	}
	return p.at
}

func (d *detector) startTrip(p point, prev state) {
	d.interruptCharge(p, prev)
	after := later(d.lastNotRunning, prev.seenAt(FieldOdometer))
	if after.IsZero() {
		after = p.at
	}
	startSoC, startRange := prev.snap.SoC, prev.snap.RangeKm
	if engAt := d.st.snap.Engine.At; !engAt.IsZero() && !engAt.Before(after) && !engAt.After(p.at) {
		var cur socReading
		if p.snap.Covers&FieldSoC != 0 && d.st.snap.SoC.OK && !d.st.snap.SoC.At.IsZero() {
			cur = socReadingOf(&d.st)
		}
		startSoC, startRange = d.startEnergy(startSoC, startRange, engAt, cur)
	}
	tb := &tripBuilder{
		t: Trip{
			DetectedAt:      p.at,
			Start:           Bounds{After: after, Before: d.narrow(p.at, after, d.st.snap.Engine.At)},
			StartOdometerKm: prev.snap.OdometerKm,
			StartSoC:        startSoC,
			StartRangeKm:    startRange,
			From:            prev.snap.Position,
			OutsideTempC:    d.outside,
		},
		phase:        tripDriving,
		lastRunning:  p.at,
		runningOdo:   d.st.snap.OdometerKm,
		departureRow: prev.rowAt(FieldPosition),
		fuel:         d.meterIn(&prev),
	}
	tb.run.reset(prev.snap)
	d.trip = tb
}

// reconstructTrip opens a trip that was not seen: the odometer rose since its last
// reading. It started after that reading; its start values are those of that time.
func (d *detector) reconstructTrip(p point, prev state) {
	m := d.odoMark
	after, fromCar := d.unseenSince(prev)
	startSoC, startRange := m.snap.SoC, m.snap.RangeKm
	run := d.idleRun
	hints := []time.Time{d.st.snap.OdometerKm.At}
	b := d.parked
	switch {
	case fromCar && d.driveToCharge():
		after, startSoC, startRange = b.previous.soc.At, b.previous.soc, Value[float64]{}
		run = energyRun{soc: b.latest.soc, frozen: true}
		hints = append(hints, b.latest.soc.At)
	case fromCar && b.unplug.OK && b.plug.At.Equal(after) && b.unplug.At.After(d.charged) && b.unplug.At.Before(d.st.snap.OdometerKm.At):
		after, startSoC, startRange = b.unplug.At, b.unplug, Value[float64]{}
	case fromCar && d.charge != nil && !d.charge.c.Reconstructed && !d.charge.c.Start.Before.After(after) && d.st.snap.Charging.V == ChargingActive:
		// The old distance was already read charging. An in-charge level
		// cannot establish the departure level of the drive to the plug.
		startSoC, startRange = Value[float64]{}, Value[float64]{}
	case fromCar && d.charged.After(after) && d.charged.Before(d.st.snap.OdometerKm.At):
		// The vehicle charged after the odometer it had parked with, before the new one:
		// nothing tells whether it drove before or after the charge, nor at which level
		// it left. A trip without energy is better than one across a charge.
		startSoC, startRange = Value[float64]{}, Value[float64]{}
	case fromCar:
		startSoC, startRange = d.startEnergy(startSoC, startRange, after)
	}
	// A trip that ended before the ended charge did was the drive to it, not away from
	// it: the charge still waits for its position. One that may have ended after it
	// leaves it waiting only for a position the vehicle recorded before it ended, which
	// cannot be another place's (some vehicles stamp the odometer when they upload it).
	// Without the vehicle's timestamps, nothing tells: the charge takes the position it has.
	if e := d.ended; e != nil && d.narrow(p.at, after, d.st.snap.OdometerKm.At).After(e.c.End.After) {
		if d.p.VehicleTimestamps {
			e.until = e.c.End.Before
		} else {
			d.releaseCharge()
		}
	}
	d.trip = &tripBuilder{
		t: Trip{
			DetectedAt:      p.at,
			Reconstructed:   true,
			Start:           Bounds{After: after},
			End:             Bounds{After: after},
			StartOdometerKm: prev.snap.OdometerKm,
			StartSoC:        startSoC,
			StartRangeKm:    startRange,
			From:            m.snap.Position,
			Capacity:        d.capacity(),
		},
		phase:        tripEnding,
		stopAt:       p.at,
		endLimit:     p.at,
		hints:        hints,
		departureRow: m.rowAt(FieldPosition),
		fuel:         d.meterIn(&prev), // often read after the odometer m is at
		run:          run,
	}
}

// startEnergy returns the state of charge and range for a trip whose start the vehicle
// dated at at: soc and rng as read, unless VehicleTimestamps is on and the vehicle
// measured soc after at. Then it returns the last level measured at or before at (from
// socHistory or any eligible reading in extra, such as the current record), or absent
// when none was: a trip without energy is better than one at 0 %.
func (d *detector) startEnergy(soc, rng Value[float64], at time.Time, extra ...socReading) (Value[float64], Value[float64]) {
	if !d.p.VehicleTimestamps || at.IsZero() || !soc.OK || soc.At.IsZero() || !soc.At.After(at) {
		return soc, rng
	}
	var best socReading
	consider := func(r socReading) {
		if !r.soc.OK || r.soc.At.IsZero() || r.soc.At.After(at) {
			return
		}
		if !best.soc.OK || r.soc.At.After(best.soc.At) {
			best = r
			return
		}
		if r.soc.At.Equal(best.soc.At) {
			if r.soc.V == best.soc.V && !r.rng.OK && best.rng.OK {
				return
			}
			best = r
		}
	}
	for _, r := range d.socHistory {
		consider(r)
	}
	for _, r := range extra {
		consider(r)
	}
	return best.soc, best.rng
}

// unseenSince returns when the trip the odometer reveals started at the earliest: after
// the previous odometer reading was last read. Unless the source kept returning it after
// the vehicle recorded the new one (a source that returns the vehicle's last upload, the
// vehicle uploading as it parks or charges), or may have (a source that may freeze,
// Record.MayFreeze, whatever its checks: the vehicle drives without uploading): its
// readings of the old one then tell nothing of the vehicle, and the trip started after
// the vehicle recorded it (the second return value is then true). A new one stamped
// before the old one was even fetched, which the source would have returned then, or an
// old one stamped after it was fetched, is on another clock than the reads (a
// simulator's, a vehicle's ahead): the stamps tell nothing.
func (d *detector) unseenSince(prev state) (time.Time, bool) {
	checked, old, now := prev.seenAt(FieldOdometer), prev.snap.OdometerKm.At, d.st.snap.OdometerKm.At
	if d.p.VehicleTimestamps && !old.IsZero() && !now.IsZero() && old.Before(now) &&
		!now.Before(prev.rowAt(FieldOdometer)) && !old.After(prev.rowAt(FieldOdometer)) &&
		(now.Before(checked) || prev.mayFreeze(FieldOdometer)) {
		return old, true
	}
	return checked, false
}

// resumeTrip continues a trip seen running again before it reached a new position. A
// reconstructed trip becomes an observed one: it started at the latest when it was
// detected.
func (d *detector) resumeTrip(tb *tripBuilder, p point) {
	if tb.t.Reconstructed {
		tb.t.Reconstructed = false
		tb.t.Start.Before = d.narrow(tb.t.DetectedAt, tb.t.Start.After, tb.hints...)
		tb.t.OutsideTempC = d.outside
	}
	tb.phase, tb.lastRunning, tb.runningOdo, tb.outOfReach = tripDriving, p.at, d.st.snap.OdometerKm, time.Time{}
	tb.stopAt, tb.endLimit, tb.hints = time.Time{}, time.Time{}, nil
	tb.plugSoC, tb.plugRange = Value[float64]{}, Value[float64]{}
	tb.run.frozen, tb.outOfRun = tb.run.frozen && !tb.outOfRun, false
	tb.t.End, tb.t.Capacity = Bounds{}, Value[Capacity]{}
}

// checkArrival takes a position read after the departure one as the arrival, unless
// the vehicle recorded it before the arrival it has (when its timestamps are trusted
// and both have one), that arrival being within end, the trip's end bound.
// Assumption: the vehicle uploads its position at the end of a trip only.
func (tb *tripBuilder) checkArrival(st *state, stamps bool, end time.Time) {
	pos := st.snap.Position
	// An arrival recorded after the trip had surely ended (a drive further) is no
	// arrival to keep against an older position.
	older := stamps && tb.arrived && !pos.At.IsZero() && !tb.t.To.At.IsZero() &&
		!tb.t.To.At.After(end) && pos.At.Before(tb.t.To.At)
	if pos.OK && st.rowAt(FieldPosition).After(tb.departureRow) && !older {
		tb.t.To, tb.arrived = pos, true
	}
}

// finishTrip ends the trip with the readings up to st: those before the one that ends
// it, a trip starting or the settle window over, which may already be on the way.
// A trip that never moved, its odometer and its position the same at both ends (put in
// drive and back, to unplug), is none.
func (d *detector) finishTrip(st *state) {
	if t := d.buildTrip(d.trip, st); !t.stayed() {
		d.res.Trips = append(d.res.Trips, t)
	}
	d.trip = nil
}

func (d *detector) buildTrip(tb *tripBuilder, st *state) Trip {
	t, s := tb.t, st.snap
	t.End.Before = d.narrow(tb.endLimit, t.End.After, append(tb.hints, t.To.At)...)
	if t.Reconstructed && t.Start.Before.IsZero() {
		t.Start.Before = t.End.Before
	}
	t.EndOdometerKm = s.OdometerKm
	t.DistanceKm = diff(t.EndOdometerKm, t.StartOdometerKm)
	t.EndSoC, t.EndRangeKm = tb.run.soc, tb.run.rng
	// Plugged in on arrival, the first charging level is an upper bound on
	// the arrival level. Keep it only if it improves on the last driving
	// reading and the car did not date it outside the trip's settle window.
	if level := tb.plugSoC; level.OK && t.EndSoC.OK && level.V < t.EndSoC.V &&
		(!d.p.VehicleTimestamps || level.At.IsZero() ||
			(!level.At.Before(later(t.Start.Before, t.EndSoC.At)) && level.At.Before(t.End.Before.Add(d.p.SettleWindow)))) {
		t.EndSoC, t.EndRangeKm = level, tb.plugRange
	}
	// A trip revealed by the odometer, then the vehicle read charging lower: the SoC it
	// ended at was never read. One seen driving was read to its end, or close to it.
	if t.Reconstructed && tb.run.fell {
		t.EndSoC, t.EndRangeKm = Value[float64]{}, Value[float64]{}
	}
	t.EnergyKWh = energy(t.StartSoC, t.EndSoC, t.Capacity)
	t.Fuel = tripFuel(tb.fuel, d.meterIn(st), t.DistanceKm, d.p)
	// The trip statistics of a reconstructed trip may describe another one.
	if !t.Reconstructed && !st.rowAt(FieldTripMeter).Before(tb.stopAt) {
		t.TripMeterKm, t.ConsumptionKWhPer100km = s.TripMeterKm, s.ConsumptionKWhPer100km
	}
	return t
}

// meterIn is the trip meter st tells at its odometer: none when the vehicle dated the meter
// before the odometer, for it may miss a drive made since.
func (d *detector) meterIn(st *state) fuelMeter {
	odometer := stamp(st.snap.OdometerKm, st.rowAt(FieldOdometer), d.p)
	if stamp(st.snap.TripMeterKm, st.rowAt(FieldTripMeter), d.p).Before(odometer.Add(-d.p.MaxUploadSpan)) {
		return fuelMeter{}
	}
	return fuelMeterOf(st.snap)
}

// stayedM is how far apart a trip's ends may be read and the trip be none: a fix
// wanders a few metres, parked.
const stayedM = 25

// stayed reports whether the trip never moved: an observed trip whose odometer did not
// change, and whose arrival was read within stayedM of its departure.
func (t Trip) stayed() bool {
	return !t.Reconstructed && t.DistanceKm.OK && t.DistanceKm.V == 0 &&
		t.From.OK && t.To.OK && distanceM(t.From.V, t.To.V) <= stayedM
}
