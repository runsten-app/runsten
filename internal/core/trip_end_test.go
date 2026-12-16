package core

import (
	"reflect"
	"testing"
	"time"
)

func sleep(st SleepState) Snapshot {
	return Snapshot{Covers: FieldSleep, Sleep: Some(st, time.Time{})}
}

// joined merges snapshots read in one response (a Tesla's vehicle_data).
func joined(ss ...Snapshot) Snapshot {
	var out Snapshot
	for _, s := range ss {
		out.merge(s)
		out.Covers |= s.Covers
	}
	return out
}

// A car that falls asleep or out of reach right after a drive, before any reading shows
// it parked, is read parked only when it wakes, hours later, to charge: the trip ended
// when it was last read driving, not when it woke.
func TestTripEndedOutOfReach(t *testing.T) {
	// Its fix a little older than the reading.
	driving := func(km float64, p Position, at int, soc float64) Record {
		return rec(at, at, joined(read(EngineRunning, km, p, m(at).Add(-5*time.Second)), nrg(soc, ChargingIdle)))
	}
	before := []Record{
		rec(0, 0, capacity(75)),
		rec(0, 0, joined(read(EngineStopped, 1000, home, m(0)), nrg(80, ChargingIdle))),
		driving(1000, home, 10, 80),
		driving(1010, home, 20, 78),
		driving(1020, work, 30, 75),
	}
	woken := func(km float64, at int) []Record {
		return []Record{
			rec(at, at, joined(read(EngineStopped, km, work, m(at)), charging(74, 11000, AC))),
			rec(at+60, at+60, joined(read(EngineStopped, km, work, m(at+60)), charging(90, 11000, AC))),
			rec(at+70, at+90, joined(read(EngineStopped, km, work, m(at+70)), nrg(90, ChargingDone))),
		}
	}
	tests := []struct {
		name       string
		between    []Record
		woken      []Record
		end        Bounds
		distanceKm float64
		endSoC     float64
	}{
		{
			name:       "asleep",
			between:    []Record{rec(32, 200, sleep(Asleep)), rec(60, 200, joined(odo(1020), nrg(74, ChargingIdle)))},
			woken:      woken(1020, 300),
			end:        Bounds{After: m(30), Before: m(32)},
			distanceKm: 20,
			endSoC:     75,
		},
		{
			name:       "offline, the odometer where it was",
			between:    []Record{rec(32, 200, sleep(Offline))},
			woken:      woken(1020, 300),
			end:        Bounds{After: m(30), Before: m(32)},
			distanceKm: 20,
			endSoC:     75,
		},
		{
			// Read parked lower when it wakes: what it lost parked, after the trip's end.
			name:    "offline, then read parked lower",
			between: []Record{rec(32, 200, sleep(Offline))},
			woken: append([]Record{rec(290, 295, joined(read(EngineStopped, 1020, work, m(290)), nrg(70, ChargingIdle)))},
				woken(1020, 300)...),
			end:        Bounds{After: m(30), Before: m(32)},
			distanceKm: 20,
			endSoC:     75,
		},
		{
			// Its SoC read alone on waking, before the response that tells it parked
			// (a Tesla's charge_state without its drive_state): a loss parked all the same.
			name:       "offline, then its SoC alone lower",
			between:    []Record{rec(32, 200, sleep(Offline)), rec(290, 290, nrg(70, ChargingIdle))},
			woken:      woken(1020, 300),
			end:        Bounds{After: m(30), Before: m(32)},
			distanceKm: 20,
			endSoC:     75,
		},
		{
			// Out of reach on the way (no network): it went on driving, and was read
			// parked further.
			name:       "offline, the odometer further",
			between:    []Record{rec(32, 200, sleep(Offline))},
			woken:      woken(1050, 300),
			end:        Bounds{After: m(30), Before: m(300)},
			distanceKm: 50,
			endSoC:     75,
		},
		{
			name: "offline, then driving again",
			between: []Record{
				rec(32, 40, sleep(Offline)),
				rec(41, 41, sleep(Awake)),
				driving(1040, work, 42, 70),
			},
			woken:      woken(1045, 50),
			end:        Bounds{After: m(42), Before: m(50)},
			distanceKm: 45,
			endSoC:     70,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records := append(append(append([]Record{}, before...), tt.between...), tt.woken...)
			res := derived(t, records, Cursor{}, DefaultParams(), nil)
			if len(res.Trips) != 1 {
				t.Fatalf("trips %+v", res.Trips)
			}
			tr := res.Trips[0]
			if tr.End != tt.end {
				t.Errorf("trip ends in %v, want %v", tr.End, tt.end)
			}
			if tr.DistanceKm != val(tt.distanceKm) {
				t.Errorf("distance %+v, want %v", tr.DistanceKm, tt.distanceKm)
			}
			// The SoC it ended at, and its energy over the same span: what it lost parked
			// after it was read no more is no part of it.
			if !tr.EndSoC.OK || tr.EndSoC.V != tt.endSoC || !tr.EnergyKWh.OK || tr.EnergyKWh.V != (80-tt.endSoC)*0.75 {
				t.Errorf("end SoC %+v, energy %+v, want %v", tr.EndSoC, tr.EnergyKWh, tt.endSoC)
			}
			if tr.To.V != work {
				t.Errorf("arrival %+v, want work", tr.To)
			}
			if len(res.Charges) != 1 {
				t.Errorf("charges %+v", res.Charges)
			}
			if trips, charges := deriveIncrementally(t, records, DefaultParams()); !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
				t.Errorf("incremental:\n%+v %+v\nrebuild:\n%+v %+v", trips, charges, res.Trips, res.Charges)
			}
		})
	}
}

// A trip bounded at its first reading out of reach stops following the state of charge;
// driven on before it reached a new position, it follows it again to its real end.
func TestTripResumedAfterAStopOutOfReach(t *testing.T) {
	// No position on the way: the reading parked tells no arrival, and the drive may resume.
	engine := func(e EngineState, km, soc float64, st ChargingStatus) Snapshot {
		return joined(Snapshot{
			Covers:     FieldEngine | FieldOdometer,
			Engine:     Some(e, time.Time{}),
			OdometerKm: Some(km, time.Time{}),
		}, nrg(soc, st))
	}
	records := []Record{
		rec(0, 0, capacity(75)),
		rec(0, 0, joined(read(EngineStopped, 1000, home, m(0)), nrg(80, ChargingIdle))),
		rec(10, 10, engine(EngineRunning, 1010, 78, ChargingIdle)),
		rec(30, 30, engine(EngineRunning, 1020, 75, ChargingIdle)),
		rec(32, 38, sleep(Offline)),
		// Parked where it was last read running: the trip ended out of reach, at 75%.
		rec(40, 40, engine(EngineStopped, 1020, 74, ChargingIdle)),
		// Then driven on: the run follows the state of charge again.
		rec(42, 42, engine(EngineRunning, 1021, 73, ChargingIdle)),
		rec(50, 50, engine(EngineRunning, 1040, 70, ChargingIdle)),
		rec(60, 60, joined(read(EngineStopped, 1040, work, m(60)), nrg(70, ChargingIdle))),
		rec(90, 90, joined(read(EngineStopped, 1040, work, m(60)), nrg(70, ChargingIdle))),
	}
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 {
		t.Fatalf("trips %+v", res.Trips)
	}
	tr := res.Trips[0]
	if want := (Bounds{After: m(50), Before: m(60)}); tr.End != want {
		t.Errorf("trip ends in %v, want %v", tr.End, want)
	}
	if !tr.EndSoC.OK || tr.EndSoC.V != 70 || !tr.EnergyKWh.OK || tr.EnergyKWh.V != (80-70)*0.75 {
		t.Errorf("end SoC %+v, energy %+v, want 70%%", tr.EndSoC, tr.EnergyKWh)
	}
	if trips, _ := deriveIncrementally(t, records, DefaultParams()); !reflect.DeepEqual(trips, res.Trips) {
		t.Errorf("incremental:\n%+v\nrebuild:\n%+v", trips, res.Trips)
	}
}

// stale is a reading of a source that returns the car's last upload, stamped by the
// car at minute at: its odometer, its engine and its energy.
func stale(at int, km, soc float64, st ChargingStatus) Snapshot {
	ts := m(at)
	s := joined(nrg(soc, st), odo(km), engine(EngineStopped))
	s.OdometerKm.At, s.Engine.At, s.SoC.At, s.RangeKm.At, s.Charging.At = ts, ts, ts, ts, ts
	return s
}

// A source that keeps returning the car's last upload while it drives unseen, and is
// read next with the car already charging: each check of the old upload tells nothing
// of the car, and the SoC read charging is not the one the drive ended at.
func TestUnseenDriveOnAStaleSource(t *testing.T) {
	records := []Record{
		rec(0, 0, capacity(64)),
		rec(0, 120, stale(0, 1000, 77, ChargingIdle)),
		// Driven from minute 10 to 60, charging from 62: first read at 130.
		rec(130, 135, stale(62, 1143, 50, ChargingActive)),
		rec(140, 145, stale(140, 1143, 67, ChargingActive)),
		rec(150, 160, stale(150, 1143, 76, ChargingDone)),
	}
	// The odometer and the energy read apart, in responses of their own (Pleos' driving
	// and batteries).
	var apart []Record
	for _, r := range records {
		for _, f := range []Field{FieldOdometer | FieldEngine, energyFields, FieldCapacity} {
			if r.Snapshot.Covers&f != 0 {
				part := r
				part.Snapshot.Covers &= f
				apart = append(apart, part)
			}
		}
	}
	tests := []struct {
		name string
		p    func(*Params)
		trip Bounds
	}{
		{name: "vehicle timestamps", p: func(*Params) {}, trip: Bounds{After: m(0), Before: m(62)}},
		// Without them, the checks are all there is.
		{name: "polling alone", p: func(p *Params) { p.VehicleTimestamps = false }, trip: Bounds{After: m(120), Before: m(130)}},
	}
	for _, tt := range tests {
		for name, records := range map[string][]Record{"together": records, "apart": apart} {
			t.Run(tt.name+", "+name, func(t *testing.T) {
				checkUnseenDrive(t, records, tt.p, tt.trip)
			})
		}
	}
}

// A source that may freeze returns the car's last upload until it uploads again: a check
// before the new upload's stamp tells nothing of the car either, and the drive started
// after the car recorded the old one. A source that does not freeze tells the car parked
// until its last check.
func TestUnseenDriveUploadedAfterTheLastCheck(t *testing.T) {
	records := func(freeze bool) []Record {
		rs := []Record{
			rec(0, 0, capacity(64)),
			rec(0, 120, stale(0, 1000, 77, ChargingIdle)),
			// Driven from minute 10 to 124, charging from 125: first read at 130.
			rec(130, 135, stale(125, 1143, 50, ChargingActive)),
			rec(140, 145, stale(140, 1143, 67, ChargingActive)),
			rec(150, 160, stale(150, 1143, 76, ChargingDone)),
		}
		for i := range rs {
			rs[i].MayFreeze = freeze
		}
		return rs
	}
	tests := []struct {
		name   string
		freeze bool
		p      func(*Params)
		trip   Bounds
	}{
		{name: "a source that may freeze", freeze: true, p: func(*Params) {}, trip: Bounds{After: m(0), Before: m(125)}},
		{name: "a source that does not freeze", p: func(*Params) {}, trip: Bounds{After: m(120), Before: m(125)}},
		{name: "polling alone", freeze: true, p: func(p *Params) { p.VehicleTimestamps = false }, trip: Bounds{After: m(120), Before: m(130)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkUnseenDrive(t, records(tt.freeze), tt.p, tt.trip)
		})
	}
}

// The car last read already charging, then charging again lower after a drive it did not
// send: the SoC the drive ended at was never read either.
func TestUnseenDriveBetweenTwoCharges(t *testing.T) {
	res := derived(t, []Record{
		rec(0, 0, capacity(64)),
		rec(0, 120, stale(0, 1000, 77, ChargingActive)),
		rec(130, 135, stale(62, 1143, 50, ChargingActive)),
		rec(140, 145, stale(140, 1143, 67, ChargingActive)),
	}, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 || !res.Trips[0].Reconstructed {
		t.Fatalf("trips %+v", res.Trips)
	}
	if tr := res.Trips[0]; tr.EndSoC.OK || tr.EnergyKWh.OK {
		t.Errorf("trip's SoC %+v to %+v, energy %+v: want 77 to unknown", tr.StartSoC, tr.EndSoC, tr.EnergyKWh)
	}
}

// Stamps on another clock than the reads (a simulator's, days behind): the new one
// before the old one was even fetched, which a source returning the last upload would
// have returned then, tells nothing; the checks bound the drive.
func TestUnseenDriveStampedOnAnotherClock(t *testing.T) {
	behind := func(s Snapshot) Snapshot {
		const d = -3 * 24 * time.Hour
		s.OdometerKm.At, s.Engine.At, s.SoC.At = s.OdometerKm.At.Add(d), s.Engine.At.Add(d), s.SoC.At.Add(d)
		s.RangeKm.At, s.Charging.At = s.RangeKm.At.Add(d), s.Charging.At.Add(d)
		return s
	}
	for _, freeze := range []bool{false, true} {
		records := []Record{
			rec(0, 0, capacity(64)),
			rec(0, 120, behind(stale(0, 1000, 77, ChargingIdle))),
			rec(130, 135, behind(stale(62, 1143, 50, ChargingActive))),
			rec(140, 145, behind(stale(140, 1143, 67, ChargingActive))),
			rec(150, 160, behind(stale(150, 1143, 76, ChargingDone))),
		}
		for i := range records {
			records[i].MayFreeze = freeze
		}
		res := derived(t, records, Cursor{}, DefaultParams(), nil)
		if len(res.Trips) != 1 || res.Trips[0].Start.After != m(120) {
			t.Errorf("may freeze %v: trips %+v, want one started after %v", freeze, res.Trips, m(120))
		}
	}
}

// The old reading stamped after the one that reveals the drive was fetched: a vehicle
// clock ahead of the reads', which tells nothing; the checks bound the drive, which
// never starts after it ends.
func TestUnseenDriveStampedAhead(t *testing.T) {
	ahead := func(s Snapshot) Snapshot {
		const d = 3 * time.Hour
		s.OdometerKm.At, s.Engine.At, s.SoC.At = s.OdometerKm.At.Add(d), s.Engine.At.Add(d), s.SoC.At.Add(d)
		s.RangeKm.At, s.Charging.At = s.RangeKm.At.Add(d), s.Charging.At.Add(d)
		return s
	}
	records := []Record{
		rec(0, 0, capacity(64)),
		rec(0, 120, ahead(stale(0, 1000, 77, ChargingIdle))),
		rec(130, 135, ahead(stale(125, 1143, 50, ChargingActive))),
	}
	for i := range records {
		records[i].MayFreeze = true
	}
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 || res.Trips[0].Start.After != m(120) || res.Trips[0].End.Before.Before(res.Trips[0].Start.After) {
		t.Errorf("trips %+v, want one started after %v", res.Trips, m(120))
	}
}

// checkUnseenDrive derives the unseen drive and the charge after it: the trip within
// want, its distance known, its SoC at the end unknown.
func checkUnseenDrive(t *testing.T, records []Record, params func(*Params), want Bounds) {
	t.Helper()
	p := DefaultParams()
	params(&p)
	res := derived(t, records, Cursor{}, p, nil)
	if len(res.Trips) != 1 {
		t.Fatalf("trips %+v", res.Trips)
	}
	tr := res.Trips[0]
	if !tr.Reconstructed || tr.Start.After != want.After || tr.End.Before != want.Before {
		t.Errorf("trip in [%v, %v], want [%v, %v]", tr.Start.After, tr.End.Before, want.After, want.Before)
	}
	if tr.StartSoC != Some(77.0, m(0)) || tr.EndSoC.OK || tr.EnergyKWh.OK || tr.EndRangeKm.OK {
		t.Errorf("trip's SoC %+v to %+v, energy %+v, range at its end %+v: want 77 to unknown",
			tr.StartSoC, tr.EndSoC, tr.EnergyKWh, tr.EndRangeKm)
	}
	if tr.DistanceKm != val(143) {
		t.Errorf("distance %+v", tr.DistanceKm)
	}
	if len(res.Charges) != 1 || res.Charges[0].StartSoC.V != 50 {
		t.Errorf("charges %+v", res.Charges)
	}
	if trips, charges := deriveIncrementally(t, records, p); !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
		t.Errorf("incremental:\n%+v %+v\nrebuild:\n%+v %+v", trips, charges, res.Trips, res.Charges)
	}
}

func TestChargingAtArrival(t *testing.T) {
	stop := read(EngineStopped, 1037, work, m(60))
	plug := charging(38, 7400, AC)
	old := plug
	old.SoC.At, old.Charging.At = m(1), m(1)
	driving := nrg(44, ChargingIdle)
	driving.SoC.At = m(50)
	delayed := plug
	delayed.SoC.At, delayed.Charging.At = m(40), m(40)
	late := plug
	late.SoC.At, late.Charging.At = m(95), m(95)
	parked := stop
	parked.Engine.At = m(60)
	for _, tt := range []struct {
		name     string
		end      []Record
		pollOnly bool
		want     float64
	}{
		{"one response", []Record{rec(60, 60, joined(stop, plug))}, false, 38},
		{"same time", []Record{rec(60, 60, plug), rec(60, 60, stop)}, false, 38},
		{"before departure", []Record{rec(60, 60, stop), rec(61, 61, old)}, false, 47},
		{"older than last level", []Record{rec(50, 50, driving), rec(60, 60, stop), rec(61, 61, delayed)}, false, 44},
		{"parked long before upload", []Record{rec(95, 95, parked), rec(96, 96, late)}, false, 47},
		{"polling alone", []Record{rec(60, 60, stop), rec(61, 61, old)}, true, 38},
		{"settled", []Record{rec(60, 60, stop), rec(75, 75, plug)}, false, 47},
		{"already rising", []Record{rec(60, 60, stop), rec(61, 61, charging(48, 7400, AC))}, false, 47},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			p.VehicleTimestamps = !tt.pollOnly
			rs := []Record{
				rec(0, 0, joined(read(EngineStopped, 1000, home, m(0)), nrg(47, ChargingIdle))),
				rec(5, 5, engine(EngineRunning)),
			}
			res := derived(t, append(rs, tt.end...), Cursor{}, p, nil)
			if len(res.Trips) != 1 || !res.Trips[0].EndSoC.OK || res.Trips[0].EndSoC.V != tt.want {
				t.Errorf("trips %+v, want end SoC %v", res.Trips, tt.want)
			}
		})
	}
}

// A stop without a new position can be part of a longer trip. After charging
// there, its first charging level no longer bounds the final arrival level.
func TestResumedTripDropsPlugEstimate(t *testing.T) {
	rs := []Record{
		rec(0, 0, joined(engine(EngineStopped), nrg(60, ChargingIdle))),
		rec(5, 5, engine(EngineRunning)),
		rec(10, 10, joined(engine(EngineStopped), charging(50, 7400, AC))),
		rec(18, 18, nrg(70, ChargingDone)),
		rec(20, 20, engine(EngineRunning)),
		rec(40, 40, joined(engine(EngineStopped), nrg(55, ChargingIdle))),
	}
	res := derived(t, rs, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 || res.Trips[0].EndSoC != val(60) || res.Trips[0].EndRangeKm != val(240) {
		t.Errorf("want the level and range frozen before charging, got %+v", res.Trips)
	}
}
