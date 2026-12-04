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
	}{
		{
			name:       "asleep",
			between:    []Record{rec(32, 200, sleep(Asleep)), rec(60, 200, joined(odo(1020), nrg(74, ChargingIdle)))},
			woken:      woken(1020, 300),
			end:        Bounds{After: m(30), Before: m(32)},
			distanceKm: 20,
		},
		{
			name:       "offline, the odometer where it was",
			between:    []Record{rec(32, 200, sleep(Offline))},
			woken:      woken(1020, 300),
			end:        Bounds{After: m(30), Before: m(32)},
			distanceKm: 20,
		},
		{
			// Out of reach on the way (no network): it went on driving, and was read
			// parked further.
			name:       "offline, the odometer further",
			between:    []Record{rec(32, 200, sleep(Offline))},
			woken:      woken(1050, 300),
			end:        Bounds{After: m(30), Before: m(300)},
			distanceKm: 50,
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
