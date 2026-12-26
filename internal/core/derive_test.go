package core

import (
	"math"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"
)

var t0 = time.Date(2026, 9, 28, 6, 0, 0, 0, time.UTC)

// m returns t0 plus n minutes.
func m(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }

// rec is a record fetched at minute f and checked again at minute c (c < f: never).
func rec(f, c int, s Snapshot) Record {
	if c < f {
		c = f
	}
	return Record{FetchedAt: m(f), CheckedAt: m(c), Snapshot: s}
}

var (
	home = Position{Lat: 45.764, Lon: 4.8357}
	work = Position{Lat: 45.7797, Lon: 4.927}
)

func engine(e EngineState) Snapshot {
	return Snapshot{Covers: FieldEngine, Engine: Some(e, time.Time{})}
}

func odo(km float64) Snapshot {
	return Snapshot{Covers: FieldOdometer, OdometerKm: Some(km, time.Time{})}
}

func loc(p Position, ts time.Time) Snapshot {
	return Snapshot{Covers: FieldPosition, Position: Some(p, ts)}
}

func capacity(kwh float64) Snapshot {
	return Snapshot{Covers: FieldCapacity, CapacityKWh: Some(kwh, time.Time{})}
}

const energyFields = FieldSoC | FieldRange | FieldCharging | FieldConnection | FieldChargeType | FieldPower | FieldTargetSoC

// nrg is an energy reading: SoC, its range and usable level, status, and the cable
// connected unless idle.
func nrg(soc float64, st ChargingStatus) Snapshot {
	s := Snapshot{
		Covers: energyFields, SoC: Some(soc, time.Time{}), RangeKm: Some(soc*4, time.Time{}),
		UsableSoC: Some(soc-1, time.Time{}),
		Charging:  Some(st, time.Time{}), TargetSoC: Some(80.0, time.Time{}),
		Connection: Some(Connected, time.Time{}),
	}
	if st == ChargingIdle {
		s.Connection = Some(Disconnected, time.Time{})
	}
	return s
}

func charging(soc, powerW float64, typ ChargeType) Snapshot {
	s := nrg(soc, ChargingActive)
	s.PowerW, s.ChargeType = Some(powerW, time.Time{}), Some(typ, time.Time{})
	return s
}

func val(v float64) Value[float64] { return Value[float64]{V: v, OK: true} }

// keptSpan is the retained interval of the power integration of a charge.
func keptSpan(start, end, kwh float64, gap, dur time.Duration) Value[PowerSpan] {
	return Value[PowerSpan]{V: PowerSpan{StartSoC: start, EndSoC: end, EnergyKWh: kwh, MaxGap: gap, Duration: dur}, OK: true}
}

// trip is a complete observed trip: parked at home, driving from minute 30 to 60, at
// work from minute 61.
func trip() []Record {
	return []Record{
		rec(0, 0, capacity(80)),
		rec(0, 20, engine(EngineStopped)),
		rec(0, 20, nrg(62, ChargingIdle)),
		rec(0, 20, odo(12400)),
		rec(0, 20, loc(home, m(0))),
		rec(30, 59, engine(EngineRunning)),
		rec(30, 30, nrg(61, ChargingIdle)),
		rec(45, 45, nrg(58, ChargingIdle)),
		rec(59, 59, nrg(55, ChargingIdle)),
		rec(61, 61, engine(EngineStopped)),
		rec(61, 61, odo(12432)),
		rec(61, 61, loc(work, m(60))),
	}
}

func TestDeriveTrips(t *testing.T) {
	tests := []struct {
		name    string
		records []Record
		params  func(*Params)
		want    []Trip
	}{
		{
			name:    "observed trip",
			records: trip(),
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(59), m(60)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
				StartSoC: val(62), EndSoC: val(55), StartRangeKm: val(248), EndRangeKm: val(220),
				EnergyKWh: val(5.6), From: Some(home, m(0)), To: Some(work, m(60)),
			}},
		},
		{
			name:    "vehicle timestamps ignored",
			records: trip(),
			params:  func(p *Params) { p.VehicleTimestamps = false },
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(59), m(61)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
				StartSoC: val(62), EndSoC: val(55), StartRangeKm: val(248), EndRangeKm: val(220),
				EnergyKWh: val(5.6), From: Some(home, m(0)), To: Some(work, m(60)),
			}},
		},
		{
			// No position after the stop (a round trip deduplicated, or the location API
			// down): the trip ends without arrival once the settle window is over.
			name: "trip without final position",
			records: func() []Record {
				rs := trip()[:11]
				rs[4].CheckedAt = m(200) // unchanged position, read again after the stop
				return append(rs, rec(100, 100, nrg(55, ChargingIdle)))
			}(),
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(59), m(61)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
				StartSoC: val(62), EndSoC: val(55), StartRangeKm: val(248), EndRangeKm: val(220),
				EnergyKWh: val(5.6), From: Some(home, m(0)),
			}},
		},
		{
			// Read at the stop, the odometer and the position the vehicle sent on the way;
			// read again 3 minutes later, those it sent at the arrival: they end the trip.
			name: "end readings sent on the way, then at the arrival",
			records: func() []Record {
				mid := Position{Lat: 45.77, Lon: 4.88}
				rs := trip()[:10]
				return append(rs,
					rec(61, 61, Snapshot{Covers: FieldOdometer, OdometerKm: Some(12416.0, m(45))}),
					rec(61, 61, loc(mid, m(45))),
					rec(64, 64, Snapshot{Covers: FieldOdometer, OdometerKm: Some(12432.0, m(63))}),
					rec(64, 64, loc(work, m(63))),
				)
			}(),
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(59), m(61)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
				StartSoC: val(62), EndSoC: val(55), StartRangeKm: val(248), EndRangeKm: val(220),
				EnergyKWh: val(5.6), From: Some(home, m(0)), To: Some(work, m(63)),
			}},
		},
		{
			name: "absent values are absent, never zero",
			records: []Record{
				rec(0, 20, engine(EngineStopped)),
				rec(0, 20, Snapshot{Covers: energyFields}), // every energy value in error
				rec(0, 20, Snapshot{Covers: FieldOdometer}),
				rec(30, 59, engine(EngineRunning)),
				rec(61, 61, engine(EngineStopped)),
				rec(61, 61, loc(work, m(60))),
			},
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(59), m(60)},
				To: Some(work, m(60)),
			}},
		},
		{
			// The odometer rose between two parked readings: a trip that was never seen.
			name: "reconstructed trip",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 120, engine(EngineStopped)),
				rec(0, 20, nrg(62, ChargingIdle)),
				rec(60, 60, nrg(61, ChargingIdle)), // after the trip start
				rec(110, 120, nrg(55, ChargingIdle)),
				rec(0, 60, odo(12400)),
				rec(0, 60, loc(home, m(0))),
				rec(120, 120, odo(12432)),
				rec(120, 120, loc(work, m(100))),
			},
			want: []Trip{{
				DetectedAt: m(120), Reconstructed: true, Start: Bounds{m(60), m(100)}, End: Bounds{m(60), m(100)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
				StartSoC: val(61), EndSoC: val(55), StartRangeKm: val(244), EndRangeKm: val(220),
				EnergyKWh: val(4.8), From: Some(home, m(0)), To: Some(work, m(100)),
			}},
		},
		{
			// The odometer rose before the engine was seen running: the trip was only
			// detected early, it is an observed one.
			name: "reconstructed, then seen driving",
			records: []Record{
				rec(0, 20, engine(EngineStopped)),
				rec(0, 20, odo(12400)),
				rec(0, 0, loc(home, m(0))),
				rec(25, 25, odo(12402)),
				rec(30, 50, engine(EngineRunning)),
				rec(51, 51, engine(EngineStopped)),
				rec(51, 51, odo(12430)),
				rec(51, 51, loc(work, m(50))),
			},
			want: []Trip{{
				DetectedAt: m(25), Start: Bounds{m(20), m(25)}, End: Bounds{m(50), m(50)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12430), DistanceKm: val(30),
				From: Some(home, m(0)), To: Some(work, m(50)),
			}},
		},
		{
			name: "odometer rise below the threshold",
			records: []Record{
				rec(0, 60, odo(12400)),
				rec(120, 120, odo(12400.5)),
			},
		},
		{
			// The quota runs out while driving: no engine or odometer reading for hours, but
			// the Location API still reads the arrival. The trip ends when the engine
			// status is read again, bounded by the arrival timestamp.
			name: "quota cut in the middle of a trip",
			records: []Record{
				rec(0, 20, engine(EngineStopped)),
				rec(0, 20, odo(12400)),
				rec(0, 0, loc(home, m(0))),
				rec(30, 35, engine(EngineRunning)),
				rec(35, 35, odo(12405)),
				rec(90, 90, loc(work, m(70))),
				rec(900, 900, engine(EngineStopped)),
				rec(900, 900, odo(12432)),
			},
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(35), m(70)},
				StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
				From: Some(home, m(0)), To: Some(work, m(70)),
			}},
		},
		{
			// Running again before any new position: the same trip goes on.
			name: "short stop",
			records: []Record{
				rec(0, 20, engine(EngineStopped)),
				rec(0, 20, odo(100)),
				rec(0, 0, loc(home, m(0))),
				rec(30, 40, engine(EngineRunning)),
				rec(41, 41, engine(EngineStopped)),
				rec(45, 60, engine(EngineRunning)),
				rec(61, 61, engine(EngineStopped)),
				rec(61, 61, odo(150)),
				rec(61, 61, loc(work, time.Time{})),
			},
			want: []Trip{{
				DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(60), m(61)},
				StartOdometerKm: val(100), EndOdometerKm: val(150), DistanceKm: val(50),
				From: Some(home, m(0)), To: Some(work, time.Time{}),
			}},
		},
		{
			name: "two trips",
			records: append(trip(),
				rec(200, 210, engine(EngineRunning)),
				rec(211, 211, engine(EngineStopped)),
				rec(211, 211, odo(12465)),
				rec(211, 211, loc(home, m(211))),
			),
			params: func(p *Params) { p.ResumeBeforeArrival = false },
			want: []Trip{
				{
					DetectedAt: m(30), Start: Bounds{m(20), m(30)}, End: Bounds{m(59), m(60)},
					StartOdometerKm: val(12400), EndOdometerKm: val(12432), DistanceKm: val(32),
					StartSoC: val(62), EndSoC: val(55), StartRangeKm: val(248), EndRangeKm: val(220),
					EnergyKWh: val(5.6), From: Some(home, m(0)), To: Some(work, m(60)),
				},
				{
					DetectedAt: m(200), Start: Bounds{m(61), m(200)}, End: Bounds{m(210), m(211)},
					StartOdometerKm: val(12432), EndOdometerKm: val(12465), DistanceKm: val(33),
					StartSoC: val(55), EndSoC: val(55), StartRangeKm: val(220), EndRangeKm: val(220),
					EnergyKWh: val(0), From: Some(work, m(60)), To: Some(home, m(211)),
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			if tt.params != nil {
				tt.params(&p)
			}
			got := derived(t, tt.records, Cursor{}, p, nil)
			if len(got.Charges) != 0 {
				t.Errorf("charges: %+v", got.Charges)
			}
			checkTrips(t, got.Trips, tt.want)
		})
	}
}

func TestDeriveSleepNarrowsStartAfter(t *testing.T) {
	sleep := func(st SleepState) Snapshot {
		return Snapshot{Covers: FieldSleep, Sleep: Some(st, time.Time{})}
	}
	noVehicleTS := DefaultParams()
	noVehicleTS.VehicleTimestamps = false

	tests := []struct {
		name       string
		params     Params
		records    []Record
		wantAfter  time.Time
		wantBefore time.Time
	}{
		{
			name:   "asleep narrows trip start bound",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			// A Tesla's sleep window: awake and unread after the last odometer reading,
			// it may have driven before falling asleep, and the trip's start odometer is
			// that reading's.
			name:   "awake and unread before asleep keeps trip start bound at last odometer reading",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(5, 15, sleep(Awake)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(10),
			wantBefore: m(420),
		},
		{
			name:   "awake and unread before asleep, without vehicle timestamps",
			params: noVehicleTS,
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(5, 15, sleep(Awake)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(10),
			wantBefore: m(420),
		},
		{
			name:   "out of reach before asleep keeps trip start bound at last odometer reading",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(12, 15, sleep(Offline)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(10),
			wantBefore: m(420),
		},
		{
			// Read awake and the odometer read again since, unchanged: it did not drive
			// unseen before falling asleep.
			name:   "odometer read after the awake reading lets asleep narrow trip start bound",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(5, 15, sleep(Awake)),
				rec(16, 16, odo(100)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			// One response tells the vehicle awake and its odometer (Pleos): nothing unread.
			name:   "awake read with the odometer lets asleep narrow trip start bound",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldSleep,
					Engine:     Some(EngineStopped, time.Time{}),
					OdometerKm: Some(100.0, time.Time{}),
					Sleep:      Some(Awake, time.Time{}),
				}),
				rec(0, 10, loc(home, m(0))),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			// The awake state and the odometer fetched at the same time, apart (a Tesla's
			// vehicle and vehicle_data in one pass): nothing unread.
			name:   "awake fetched with the odometer lets asleep narrow trip start bound",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, sleep(Awake)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			// No odometer read yet: the trip's start odometer is unknown, and an asleep
			// reading still bounds its start.
			name:   "out of reach before asleep without any odometer reading lets asleep narrow trip start bound",
			params: DefaultParams(),
			records: []Record{
				rec(5, 15, sleep(Offline)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			// The odometer only confirmed, unchanged, after the awake reading.
			name:   "odometer confirmed after the awake reading lets asleep narrow trip start bound",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 16, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(5, 15, sleep(Awake)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			// Never seen running: the trip the odometer reveals starts after its last
			// reading, whatever the asleep readings.
			name:   "awake and unread before asleep, the trip reconstructed",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(5, 15, sleep(Awake)),
				rec(20, 400, sleep(Asleep)),
				rec(420, 420, engine(EngineStopped)),
				rec(420, 420, odo(105)),
				rec(420, 420, loc(work, m(420))),
			},
			wantAfter:  m(10),
			wantBefore: m(420),
		},
		{
			name:   "offline keeps trip start bound at last stopped engine",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, engine(EngineStopped)),
				rec(0, 10, odo(100)),
				rec(0, 10, loc(home, m(0))),
				rec(20, 400, sleep(Offline)),
				rec(420, 430, engine(EngineRunning)),
				rec(431, 431, engine(EngineStopped)),
				rec(431, 431, odo(105)),
				rec(431, 431, loc(work, m(431))),
			},
			wantAfter:  m(10),
			wantBefore: m(420),
		},
		{
			name:   "same-time multi-field reading with engine timestamp before asleep floor",
			params: DefaultParams(),
			records: []Record{
				rec(0, 10, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineStopped, m(0)),
					OdometerKm: Some(100.0, m(0)),
					Position:   Some(home, m(0)),
				}),
				rec(20, 400, sleep(Asleep)),
				// Engine running fetched at 420, but vehicle reports an out-of-order
				// timestamp before the Asleep floor (390 < 400): narrow ignores hints
				// before floor, so Start.Before stays at fetch time 420.
				rec(420, 420, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineRunning, m(390)),
					OdometerKm: Some(101.0, m(420)),
					Position:   Some(home, m(420)),
				}),
				rec(431, 431, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineStopped, m(431)),
					OdometerKm: Some(105.0, m(431)),
					Position:   Some(work, m(431)),
				}),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
		{
			name:   "VehicleTimestamps=false ignores vehicle timestamp and uses fetch time",
			params: noVehicleTS,
			records: []Record{
				rec(0, 10, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineStopped, m(0)),
					OdometerKm: Some(100.0, m(0)),
					Position:   Some(home, m(0)),
				}),
				rec(20, 400, sleep(Asleep)),
				rec(420, 420, Snapshot{
					Covers:     FieldEngine | FieldOdometer,
					Engine:     Some(EngineRunning, m(410)),
					OdometerKm: Some(101.0, m(420)),
				}),
				rec(431, 431, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineStopped, m(431)),
					OdometerKm: Some(105.0, m(431)),
					Position:   Some(work, m(431)),
				}),
			},
			wantAfter:  m(400),
			wantBefore: m(420),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			full := derived(t, tt.records, Cursor{}, tt.params, nil)
			if len(full.Trips) != 1 {
				t.Fatalf("got %d trips, want 1: %+v", len(full.Trips), full.Trips)
			}
			got := full.Trips[0].Start
			if !got.After.Equal(tt.wantAfter) || !got.Before.Equal(tt.wantBefore) {
				t.Errorf("Start = {%v, %v}, want {%v, %v}", got.After, got.Before, tt.wantAfter, tt.wantBefore)
			}
			trips, charges := deriveIncrementally(t, tt.records, tt.params)
			if len(charges) != 0 || !reflect.DeepEqual(trips, full.Trips) {
				t.Errorf("incremental differs from rebuild:\ninc: %+v\nfull: %+v", trips, full.Trips)
			}
		})
	}
}

func checkTrips(t *testing.T, got, want []Trip) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d trips, want %d: %+v", len(got), len(want), got)
	}
	for i := range got {
		g := got[i]
		roundTrip(&g)
		if !want[i].Capacity.OK { // not what the test is about: TestCapacity checks it
			g.Capacity = Value[Capacity]{}
		}
		if !reflect.DeepEqual(g, want[i]) {
			t.Errorf("trip %d:\n got %+v\nwant %+v", i, g, want[i])
		}
	}
}

// roundTrip drops the vehicle timestamps of the start and end values and rounds the
// estimates, so that expectations stay readable.
func roundTrip(t *Trip) {
	for _, v := range []*Value[float64]{
		&t.StartOdometerKm, &t.EndOdometerKm, &t.DistanceKm, &t.StartSoC, &t.EndSoC,
		&t.StartRangeKm, &t.EndRangeKm, &t.EnergyKWh, &t.TripMeterKm, &t.ConsumptionKWhPer100km,
	} {
		v.At = time.Time{}
		v.V = float64(int(v.V*1000+0.5)) / 1000
	}
}

func TestDeriveCharges(t *testing.T) {
	tests := []struct {
		name    string
		records []Record
		want    []Charge
	}{
		{
			name: "AC charge",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 0, loc(home, m(0))),
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 30, charging(51, 7000, AC)),
				rec(31, 80, charging(55, 7000, AC)),
				rec(81, 81, nrg(80, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(80), m(81)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(80), TargetSoC: val(80),
				EnergySoCKWh: val(24), EnergyPowerKWh: val(7), Position: Some(home, m(0)),
				// The whole charge stays below MaxSpanSoC: the span is the integral.
				Span: keptSpan(51, 55, 7, 49*time.Minute, 60*time.Minute),
			}},
		},
		{
			// A vehicle that says none as the charge starts tells no type: the next does.
			name: "type none, then AC",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 0, loc(home, m(0))),
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 30, charging(51, 7000, NoCharge)),
				rec(31, 80, charging(55, 7000, AC)),
				rec(81, 81, nrg(80, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(80), m(81)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(80), TargetSoC: val(80),
				EnergySoCKWh: val(24), EnergyPowerKWh: val(7), Position: Some(home, m(0)),
				Span: keptSpan(51, 55, 7, 49*time.Minute, 60*time.Minute),
			}},
		},
		{
			// Unplugged before the target: the charge ends at the disconnection.
			name: "interrupted charge",
			records: []Record{
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 40, charging(51, 11000, AC)),
				rec(41, 41, func() Snapshot {
					s := nrg(60, ChargingScheduled) // not an end status by itself
					s.Connection = Some(Disconnected, time.Time{})
					return s
				}()),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(40), m(41)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(60), TargetSoC: val(80),
				EnergyPowerKWh: val(11000 * 20 / 60.0 / 1000),
				Span:           keptSpan(51, 51, 11000*20/60.0/1000, 20*time.Minute, 20*time.Minute),
			}},
		},
		{
			// Past MaxSpanSoC the readings no longer extend the span: the power goes into
			// balancing the cells without raising the SoC. The integral of the whole
			// charge stays what it is.
			name: "span stops at the highest SoC",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, nrg(90, ChargingIdle)),
				rec(20, 20, charging(91, 12000, AC)),
				rec(30, 30, charging(94, 12000, AC)),
				rec(40, 40, charging(97, 12000, AC)),
				rec(50, 50, charging(100, 12000, AC)),
				rec(60, 60, nrg(100, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(50), m(60)},
				Type: Some(AC, time.Time{}), StartSoC: val(90), EndSoC: val(100), TargetSoC: val(80),
				EnergySoCKWh: val(8), EnergyPowerKWh: val(6),
				Span: keptSpan(91, 94, 2, 10*time.Minute, 10*time.Minute),
			}},
		},
		{
			// A pause cuts the integration in segments; the span keeps the one with the
			// largest SoC change.
			name: "paused charge, segment with the largest SoC change",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, nrg(40, ChargingIdle)),
				rec(20, 20, charging(41, 6000, AC)),
				rec(30, 30, charging(44, 6000, AC)),
				rec(40, 40, nrg(44, ChargingScheduled)), // the pause
				rec(50, 50, nrg(44, ChargingScheduled)),
				rec(60, 60, charging(45, 6000, AC)),
				rec(70, 70, charging(52, 6000, AC)),
				rec(80, 80, nrg(52, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(70), m(80)},
				Type: Some(AC, time.Time{}), StartSoC: val(40), EndSoC: val(52), TargetSoC: val(80),
				EnergySoCKWh: val(9.6), EnergyPowerKWh: val(2),
				Span: keptSpan(45, 52, 1, 10*time.Minute, 10*time.Minute),
			}},
		},
		{
			name: "paused charge, equal segments keep the first",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, nrg(40, ChargingIdle)),
				rec(20, 20, charging(41, 6000, AC)),
				rec(30, 30, charging(45, 6000, AC)),
				rec(40, 40, nrg(45, ChargingScheduled)),
				rec(50, 50, nrg(45, ChargingScheduled)),
				rec(60, 60, charging(46, 6000, AC)),
				rec(70, 70, charging(50, 6000, AC)),
				rec(80, 80, nrg(50, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(70), m(80)},
				Type: Some(AC, time.Time{}), StartSoC: val(40), EndSoC: val(50), TargetSoC: val(80),
				EnergySoCKWh: val(8), EnergyPowerKWh: val(2),
				Span: keptSpan(41, 45, 1, 10*time.Minute, 10*time.Minute),
			}},
		},
		{
			// A reading missing in the middle of the charge: the gap it leaves is the
			// widest of the span.
			name: "missing reading",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 20, charging(51, 6000, AC)),
				rec(40, 40, charging(55, 6000, AC)), // nothing read at 30
				rec(50, 50, charging(58, 6000, AC)),
				rec(60, 60, nrg(60, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(50), m(60)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(60), TargetSoC: val(80),
				EnergySoCKWh: val(8), EnergyPowerKWh: val(3),
				Span: keptSpan(51, 58, 3, 20*time.Minute, 30*time.Minute),
			}},
		},
		{
			// A reading without a SoC stops the span: the ones after it would add their
			// SoC change without the energy of its trapezoid.
			name: "span stops at a reading without a SoC",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 20, charging(51, 6000, AC)),
				rec(30, 30, charging(53, 6000, AC)),
				rec(40, 40, func() Snapshot { s := charging(0, 6000, AC); s.SoC = Value[float64]{}; return s }()),
				rec(50, 50, charging(57, 6000, AC)),
				rec(60, 60, nrg(58, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(50), m(60)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(58), TargetSoC: val(80),
				EnergySoCKWh: val(6.4), EnergyPowerKWh: val(3),
				Span: keptSpan(51, 53, 1, 10*time.Minute, 10*time.Minute),
			}},
		},
		{
			// A single reading with a power: no trapezoid, so no span and no integral.
			name: "single power reading",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 20, charging(51, 6000, AC)),
				rec(30, 30, nrg(52, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(20), m(30)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(52), TargetSoC: val(80),
				EnergySoCKWh: val(1.6),
			}},
		},
		{
			// The odometer is the one known at the reading that ends the charge, never
			// one read later.
			name: "odometer of the ending reading",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 0, odo(12400)),
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 30, charging(51, 7000, AC)),
				rec(31, 80, charging(55, 7000, AC)),
				rec(80, 80, odo(12432)),
				rec(81, 81, nrg(80, ChargingDone)),
				rec(90, 90, odo(12432.5)), // after the end: not taken
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(80), m(81)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(80), TargetSoC: val(80),
				EnergySoCKWh: val(24), EnergyPowerKWh: val(7),
				Span: keptSpan(51, 55, 7, 49*time.Minute, 60*time.Minute), OdometerKm: val(12432),
			}},
		},
		{
			// A pause (scheduled) neither ends the charge nor counts in the power
			// integral: no span either, the vehicle reports no charging power.
			name: "paused charge, no charging power",
			records: []Record{
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 30, func() Snapshot { s := nrg(51, ChargingActive); s.ChargeType = Some(DC, time.Time{}); return s }()),
				rec(31, 60, nrg(55, ChargingScheduled)),
				rec(61, 70, nrg(56, ChargingActive)),
				rec(71, 71, nrg(70, ChargingDone)),
			},
			want: []Charge{{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(70), m(71)},
				Type: Some(DC, time.Time{}), StartSoC: val(50), EndSoC: val(70), TargetSoC: val(80),
			}},
		},
		{
			// Charging is never seen (status not reported), but the SoC rose while parked.
			// The charge lasts as long as the SoC keeps rising.
			name: "reconstructed charge",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 60, Snapshot{Covers: energyFields, SoC: Some(40.0, time.Time{})}),
				rec(120, 120, Snapshot{Covers: energyFields, SoC: Some(60.0, m(115))}),
				rec(180, 240, Snapshot{Covers: energyFields, SoC: Some(80.0, m(170))}),
			},
			want: []Charge{{
				DetectedAt: m(120), Reconstructed: true, Start: Bounds{m(60), m(170)}, End: Bounds{m(60), m(170)},
				StartSoC: val(40), EndSoC: val(80), EnergySoCKWh: val(32),
			}},
		},
		{
			// A reconstructed charge takes the odometer known at its last rise, never one
			// read while it stayed open, and has no span: no power was read.
			name: "reconstructed charge, odometer of its last rise",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 60, Snapshot{Covers: energyFields, SoC: Some(40.0, time.Time{})}),
				rec(120, 120, odo(12400)),
				rec(120, 120, Snapshot{Covers: energyFields, SoC: Some(60.0, m(115))}),
				rec(180, 180, Snapshot{Covers: energyFields, SoC: Some(80.0, m(170))}),
				rec(190, 190, odo(12400.5)), // read after the last rise: not taken
				rec(240, 240, Snapshot{Covers: energyFields, SoC: Some(80.0, m(170))}),
			},
			want: []Charge{{
				DetectedAt: m(120), Reconstructed: true, Start: Bounds{m(60), m(170)}, End: Bounds{m(60), m(170)},
				StartSoC: val(40), EndSoC: val(80), EnergySoCKWh: val(32),
				OdometerKm: val(12400),
			}},
		},
		{
			name: "SoC rise below the threshold",
			records: []Record{
				rec(0, 60, nrg(40, ChargingIdle)),
				rec(120, 120, nrg(41, ChargingIdle)),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := derived(t, tt.records, Cursor{}, DefaultParams(), nil)
			checkCharges(t, got.Charges, tt.want)
		})
	}
}

func checkCharges(t *testing.T, got, want []Charge) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d charges, want %d: %+v", len(got), len(want), got)
	}
	for i := 0; i < len(got) && i < len(want); i++ {
		g := got[i]
		for _, v := range []*Value[float64]{&g.StartSoC, &g.EndSoC, &g.TargetSoC, &g.EnergySoCKWh, &g.EnergyPowerKWh, &g.OdometerKm, &g.StartRangeKm, &g.EndRangeKm, &g.EndUsableSoC} {
			v.At = time.Time{}
			v.V = float64(int(v.V*1000+0.5)) / 1000
		}
		if g.Span.OK {
			g.Span.V.EnergyKWh = float64(int(g.Span.V.EnergyKWh*1000+0.5)) / 1000
		}
		w := want[i]
		if !w.Capacity.OK { // not what the test is about: TestCapacity checks it
			g.Capacity = Value[Capacity]{}
		}
		// The fixtures' range is four times their SoC and their usable level one point
		// below it (nrg), or none: unless the test says otherwise, each end's are the ones
		// read with its SoC.
		if !w.StartRangeKm.OK && !w.EndRangeKm.OK && !w.EndUsableSoC.OK {
			read := func(r, soc Value[float64], f func(float64) float64) bool {
				return !r.OK || soc.OK && r == val(f(soc.V))
			}
			range4 := func(soc float64) float64 { return soc * 4 }
			usable := func(soc float64) float64 { return soc - 1 }
			if !read(g.StartRangeKm, g.StartSoC, range4) || !read(g.EndRangeKm, g.EndSoC, range4) || !read(g.EndUsableSoC, g.EndSoC, usable) {
				t.Errorf("charge %d: ranges %+v, %+v and usable level %+v not read with the SoC %+v, %+v",
					i, g.StartRangeKm, g.EndRangeKm, g.EndUsableSoC, g.StartSoC, g.EndSoC)
			}
			g.StartRangeKm, g.EndRangeKm, g.EndUsableSoC = Value[float64]{}, Value[float64]{}, Value[float64]{}
		}
		w.EnergyPowerKWh.V = float64(int(w.EnergyPowerKWh.V*1000+0.5)) / 1000
		if w.Span.OK {
			w.Span.V.EnergyKWh = float64(int(w.Span.V.EnergyKWh*1000+0.5)) / 1000
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("charge %d:\n got %+v\nwant %+v", i, g, w)
		}
	}
}

// A charge takes the first position read after its end, within the settle window and
// before a trip starts: unplugged at home and driven straight to a charger, unseen, the
// vehicle uploads its new position during the second charge, read only after its end.
func TestChargePosition(t *testing.T) {
	twoCharges := func(more ...Record) []Record {
		return append([]Record{
			rec(0, 0, capacity(80)),
			rec(0, 0, engine(EngineStopped)),
			rec(0, 62, loc(home, m(0))), // read again as the first charge ends
			rec(0, 10, nrg(50, ChargingIdle)),
			rec(20, 59, charging(51, 7000, AC)),
			rec(60, 74, nrg(60, ChargingIdle)),
			rec(75, 94, charging(55, 50000, DC)),
			rec(95, 95, nrg(80, ChargingDone)),
		}, more...)
	}
	tests := []struct {
		name    string
		records []Record
		want    Value[Position]
	}{
		{"read after the end", twoCharges(rec(96, 96, loc(work, m(77)))), Some(work, m(77))},
		{"read after the window", twoCharges(rec(111, 111, loc(work, m(77)))), Some(home, m(0))},
		{"trip first", twoCharges(rec(100, 100, engine(EngineRunning)), rec(101, 101, loc(work, m(77)))), Some(home, m(0))},
		// One reading tells both: the position may be the one read as the trip starts.
		{"read as a trip starts", twoCharges(rec(100, 100, func() Snapshot {
			s := loc(work, m(77))
			s.Covers |= FieldEngine
			s.Engine = Some(EngineRunning, time.Time{})
			return s
		}())), Some(home, m(0))},
		{"none yet", twoCharges(), Some(home, m(0))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := derived(t, tt.records, Cursor{}, DefaultParams(), nil)
			if len(res.Charges) != 2 {
				t.Fatalf("charges %+v", res.Charges)
			}
			if got := res.Charges[0].Position; got != Some(home, m(0)) {
				t.Errorf("first charge at %+v", got)
			}
			if got := res.Charges[1].Position; got != tt.want {
				t.Errorf("second charge at %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The report's day: unplugged at home, driven unseen to work, charged there. The
// readings the end of that charge triggers come in order, the odometer first, stamped
// when uploaded: it reveals the drive to work, which may as well have followed the
// charge, so the charge waits only for a position recorded before it ended. The trip a
// later odometer reading reveals starts at the position recorded before that reading.
func TestChargeAfterUnseenTrip(t *testing.T) {
	odoAt := func(km float64, at time.Time) Snapshot {
		return Snapshot{Covers: FieldOdometer, OdometerKm: Some(km, at)}
	}
	far := Position{Lat: 45.8, Lon: 4.9}
	day := func(more ...Record) []Record {
		return append([]Record{
			rec(0, 0, capacity(80)),
			rec(0, 200, engine(EngineStopped)),
			rec(0, 61, odoAt(1000, m(0))),
			rec(0, 61, loc(home, m(0))),
			rec(0, 10, nrg(50, ChargingIdle)),
			rec(20, 59, charging(51, 7000, AC)),
			rec(60, 74, nrg(60, ChargingIdle)), // unplugged at home, then driven to work
			rec(75, 94, charging(55, 50000, DC)),
			rec(95, 95, nrg(80, ChargingDone)),
		}, more...)
	}
	// The drive to work, revealed as the charge ends, stamped when uploaded.
	toWork := rec(96, 96, odoAt(1006, m(96)))
	// A drive away after the charge, the position and the odometer in one reading.
	farAway := odoAt(1012, m(99))
	farAway.Covers |= FieldPosition
	farAway.Position = Some(far, m(99))
	type ends struct{ from, to Value[Position] } // an arrival unset is not checked
	tests := []struct {
		name   string
		more   []Record
		charge Value[Position] // the second charge's
		trips  []ends
	}{
		{
			name: "the report's",
			more: []Record{
				toWork,
				rec(97, 120, loc(work, m(73))), // recorded during the charge, read just after
				rec(121, 121, odoAt(1008, m(115))),
				rec(122, 122, loc(far, m(115))),
			},
			charge: Some(work, m(73)),
			trips:  []ends{{Some(home, m(0)), Some(work, m(73))}, {Some(work, m(73)), Some(far, m(115))}},
		},
		{
			// The position recorded after the charge's end is not its own.
			name:   "driven away after the charge",
			more:   []Record{toWork, rec(100, 100, odoAt(1012, m(99))), rec(101, 120, loc(far, m(99)))},
			charge: Some(home, m(0)),
			trips:  []ends{{Some(home, m(0)), Some(far, m(99))}},
		},
		{
			// The same, the position and the odometer in one reading.
			name:   "driven away, one reading",
			more:   []Record{rec(100, 120, farAway)},
			charge: Some(home, m(0)),
			trips:  []ends{{from: Some(home, m(0))}},
		},
		{
			// The same, then at that very time the position recorded during the charge.
			name: "one reading, then the charge's position",
			more: []Record{
				rec(100, 120, farAway),
				rec(100, 120, loc(work, m(73))),
			},
			charge: Some(work, m(73)),
			trips:  []ends{{from: Some(home, m(0))}},
		},
		{
			// Read before the arrival, recorded after the trip had ended: a drive further
			// does not keep the trip from its arrival, nor the charge from its position.
			name: "drive further read first",
			more: []Record{
				toWork,
				rec(97, 97, loc(far, m(99))),
				rec(98, 120, loc(work, m(73))),
			},
			charge: Some(work, m(73)),
			trips:  []ends{{Some(home, m(0)), Some(work, m(73))}},
		},
		{
			// The position the charge ended with was recorded after its end bound (the
			// vehicle's clock ahead): it does not bound the next one from below.
			name: "position at the end past its bound",
			more: []Record{
				{FetchedAt: m(94).Add(30 * time.Second), CheckedAt: m(94).Add(30 * time.Second), Snapshot: loc(far, m(95).Add(30*time.Second))},
				toWork,
				rec(97, 120, loc(work, m(73))),
			},
			charge: Some(work, m(73)),
			trips:  []ends{{from: Some(home, m(0))}},
		},
		{
			// Older than the position the charge has: it would only stand in for it.
			name: "stale position under the bound",
			more: []Record{
				toWork,
				rec(97, 97, loc(far, m(-10))),
				rec(98, 120, loc(work, m(73))),
			},
			charge: Some(work, m(73)),
			trips:  []ends{{Some(home, m(0)), Some(work, m(73))}},
		},
		{
			// Read after the odometer, recorded before the position it had: no newer.
			name: "stale position",
			more: []Record{
				toWork,
				rec(97, 97, loc(work, m(73))),
				rec(98, 120, loc(far, m(50))),
				rec(121, 121, odoAt(1008, m(115))),
			},
			charge: Some(work, m(73)),
			trips:  []ends{{Some(home, m(0)), Some(work, m(73))}, {from: Some(work, m(73))}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := derived(t, day(tt.more...), Cursor{}, DefaultParams(), nil)
			if len(res.Charges) != 2 {
				t.Fatalf("charges %+v", res.Charges)
			}
			if got := res.Charges[0].Position; got != Some(home, m(0)) {
				t.Errorf("first charge at %+v", got)
			}
			if got := res.Charges[1].Position; got != tt.charge {
				t.Errorf("second charge at %+v, want %+v", got, tt.charge)
			}
			if len(res.Trips) != len(tt.trips) {
				t.Fatalf("trips %+v", res.Trips)
			}
			for i, w := range tt.trips {
				if tr := res.Trips[i]; tr.From != w.from || w.to.OK && tr.To != w.to {
					t.Errorf("trip %d from %+v to %+v, want %+v", i, tr.From, tr.To, w)
				}
			}
			trips, charges := deriveIncrementally(t, day(tt.more...), DefaultParams())
			if !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
				t.Errorf("incremental:\n%+v\n%+v\nrebuild:\n%+v\n%+v", trips, charges, res.Trips, res.Charges)
			}
		})
	}

	// Without the vehicle's timestamps, the drive revealed may have followed the charge.
	p := DefaultParams()
	p.VehicleTimestamps = false
	res := derived(t, day(tests[0].more...), Cursor{}, p, nil)
	if len(res.Charges) != 2 || res.Charges[1].Position != Some(home, m(0)) {
		t.Errorf("without vehicle timestamps %+v", res.Charges)
	}
	// Nor does a trip's arrival tell an older position: the latest read is.
	res = derived(t, day(tests[len(tests)-1].more...), Cursor{}, p, nil)
	if len(res.Trips) == 0 || res.Trips[0].To != Some(far, m(50)) {
		t.Errorf("arrival without vehicle timestamps %+v", res.Trips)
	}
}

// deriveIncrementally derives records as the collector would have them stored over
// time, from the cursor each derivation returns, as TestIncrementalMatchesRebuild does
// from readings.
func deriveIncrementally(t *testing.T, records []Record, p Params) ([]Trip, []Charge) {
	t.Helper()
	r := incremental(t, records, p)
	return r.Trips, r.Charges
}

// incremental derives records as the collector does, one reading time after another,
// and returns every event it kept.
func incremental(t *testing.T, records []Record, p Params) Result {
	t.Helper()
	var times []time.Time
	for _, r := range records {
		times = append(times, r.FetchedAt, r.CheckedAt)
	}
	slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
	times = slices.Compact(times)
	var trips []Trip
	var charges []Charge
	var versions []SoftwareVersion
	var refuels []Refuel
	var cursor Cursor
	var open Value[ChargeInProgress]
	for _, now := range times {
		var since []Record
		latest := map[Field]Record{}
		for _, r := range records {
			if r.FetchedAt.After(now) {
				continue
			}
			if r.CheckedAt.After(now) {
				r.CheckedAt = now
			}
			if r.FetchedAt.After(cursor.From) {
				since = append(since, r)
			} else if l, ok := latest[r.Snapshot.Covers]; !ok || r.FetchedAt.After(l.FetchedAt) {
				latest[r.Snapshot.Covers] = r
			}
		}
		for _, r := range latest {
			since = append(since, r)
		}
		res := derived(t, since, cursor, p, nil)
		trips = append(keepTrips(trips, cursor.Settled), res.Trips...)
		charges = append(keepCharges(charges, cursor.Settled), res.Charges...)
		versions = append(slices.DeleteFunc(versions, func(v SoftwareVersion) bool { return v.DetectedAt.After(cursor.Settled) }), res.Versions...)
		refuels = append(slices.DeleteFunc(refuels, func(r Refuel) bool { return r.DetectedAt.After(cursor.Settled) }), res.Refuels...)
		cursor, open = res.Cursor, res.InProgress
	}
	return Result{Trips: trips, Charges: charges, Refuels: refuels, Versions: versions, Cursor: cursor, InProgress: open}
}

// read is one reading of a vehicle that tells its engine, odometer and position at once
// (a Tesla's vehicle_data).
func read(e EngineState, km float64, p Position, at time.Time) Snapshot {
	return Snapshot{
		Covers:     FieldEngine | FieldOdometer | FieldPosition,
		Engine:     Some(e, time.Time{}),
		OdometerKm: Some(km, time.Time{}),
		Position:   Some(p, at),
	}
}

// Put in drive and back without moving (to unplug), then driven off, the reading that
// starts the drive already on the way: the first is no trip, and the drive starts from
// the odometer it had.
func TestTripThatNeverMoved(t *testing.T) {
	records := []Record{
		rec(0, 0, capacity(100)),
		rec(0, 0, read(EngineStopped, 1000, home, m(0))),
		rec(10, 10, read(EngineRunning, 1000, home, m(10))),
		rec(11, 11, read(EngineStopped, 1000, home, m(11))),
		rec(30, 30, read(EngineRunning, 1001, work, m(30))),
		rec(40, 40, read(EngineStopped, 1010, work, m(40))),
		rec(60, 60, read(EngineStopped, 1010, work, m(60))),
	}
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 {
		t.Fatalf("trips %+v", res.Trips)
	}
	if tr := res.Trips[0]; tr.StartOdometerKm.V != 1000 || tr.DistanceKm.V != 10 {
		t.Errorf("trip from %+v, distance %+v", tr.StartOdometerKm, tr.DistanceKm)
	}
	if trips, charges := deriveIncrementally(t, records, DefaultParams()); !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
		t.Errorf("never moved, incremental:\n%+v %+v\nrebuild:\n%+v %+v", trips, charges, res.Trips, res.Charges)
	}
}

// A trip ended by the next one keeps the odometer read before it: the reading that
// starts the next may already be on the way.
func TestTripEndedByTheNext(t *testing.T) {
	records := []Record{
		rec(0, 0, capacity(100)),
		rec(0, 0, read(EngineStopped, 1000, home, m(0))),
		rec(10, 10, read(EngineRunning, 1000, home, m(10))),
		rec(20, 20, read(EngineStopped, 1005, work, m(20))),
		rec(25, 25, read(EngineRunning, 1006, home, m(25))),
		rec(35, 35, read(EngineStopped, 1011, home, m(35))),
		rec(60, 60, read(EngineStopped, 1011, home, m(60))),
	}
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 2 {
		t.Fatalf("trips %+v", res.Trips)
	}
	if tr := res.Trips[0]; tr.EndOdometerKm.V != 1005 || tr.DistanceKm.V != 5 {
		t.Errorf("first trip to %+v, distance %+v", tr.EndOdometerKm, tr.DistanceKm)
	}
	if trips, charges := deriveIncrementally(t, records, DefaultParams()); !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
		t.Errorf("ended by the next, incremental:\n%+v %+v\nrebuild:\n%+v %+v", trips, charges, res.Trips, res.Charges)
	}
}

// A vehicle read on the way, the reading that starts the trip already away from the
// charger (one reading tells the engine and the position): the charge stays where it
// charged, where the trip starts from.
func TestChargeInterruptedOnTheWay(t *testing.T) {
	records := []Record{
		rec(0, 0, capacity(100)),
		rec(0, 0, engine(EngineStopped)),
		rec(0, 0, odo(1000)),
		rec(0, 0, loc(home, m(0))),
		rec(0, 0, nrg(50, ChargingIdle)),
		rec(15, 15, charging(55, 50000, DC)),
		rec(25, 25, charging(60, 50000, DC)),
		rec(30, 30, Snapshot{
			Covers: FieldEngine | FieldPosition,
			Engine: Some(EngineRunning, time.Time{}), Position: Some(work, m(30)),
		}),
		rec(30, 30, nrg(60, ChargingIdle)),
	}
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Charges) != 1 {
		t.Fatalf("charges %+v", res.Charges)
	}
	if c := res.Charges[0]; c.Position.V != home {
		t.Errorf("charge at %+v, want %+v", c.Position, home)
	}
	if trips, charges := deriveIncrementally(t, records, DefaultParams()); !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
		t.Errorf("interrupted on the way, incremental:\n%+v %+v\nrebuild:\n%+v %+v", trips, charges, res.Trips, res.Charges)
	}
}

// A trip starting while charging ends the charge; the trip's SoC ends before the next
// charge starts.
func TestTripAndCharge(t *testing.T) {
	records := []Record{
		rec(0, 0, capacity(100)),
		rec(0, 20, engine(EngineStopped)),
		rec(0, 20, odo(1000)),
		rec(0, 0, loc(home, m(0))),
		rec(0, 10, nrg(50, ChargingIdle)),
		rec(15, 25, charging(55, 50000, DC)),
		rec(30, 60, engine(EngineRunning)),
		rec(40, 40, nrg(50, ChargingIdle)),
		rec(59, 59, nrg(40, ChargingIdle)),
		rec(61, 61, engine(EngineStopped)),
		rec(61, 61, odo(1050)),
		rec(61, 61, loc(work, m(61))),
		rec(62, 62, charging(41, 50000, DC)),
		rec(63, 63, charging(50, 50000, DC)),
	}
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 || len(res.Charges) != 1 {
		t.Fatalf("trips %+v, charges %+v", res.Trips, res.Charges)
	}
	if c := res.Charges[0]; c.End != (Bounds{m(25), m(30)}) || c.EndSoC.V != 55 {
		t.Errorf("interrupted charge %+v", c)
	}
	if tr := res.Trips[0]; tr.EndSoC.V != 40 || tr.EnergyKWh.V != 15 {
		t.Errorf("trip SoC %+v → %+v, energy %+v", tr.StartSoC, tr.EndSoC, tr.EnergyKWh)
	}
}

// An unfinished trip (still waiting for its readings) is returned; a trip or a charge
// still in progress is not, and the cursor stays before them.
func TestDeriveInProgress(t *testing.T) {
	driving := trip()[:6]
	res := derived(t, driving, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 0 || !res.Cursor.Settled.Equal(m(20)) || !res.Cursor.From.Equal(m(0)) {
		t.Errorf("driving: %+v", res)
	}
	ending := trip()[:10]
	res = derived(t, ending, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 || res.Trips[0].To.OK || !res.Cursor.Settled.Equal(m(20)) {
		t.Errorf("ending: %+v", res)
	}
	res = derived(t, trip(), Cursor{}, DefaultParams(), nil)
	if !res.Cursor.Settled.Equal(m(20)) {
		t.Errorf("within the settle window: cursor %+v", res.Cursor)
	}
	res = derived(t, append(trip(), rec(100, 110, nrg(55, ChargingIdle))), Cursor{}, DefaultParams(), nil)
	if !res.Cursor.Settled.Equal(m(100)) || !res.Cursor.From.Equal(m(61)) {
		t.Errorf("settled: cursor %+v", res.Cursor)
	}
	charge := []Record{rec(0, 10, nrg(50, ChargingIdle)), rec(20, 30, charging(51, 7000, AC))}
	if res := derived(t, charge, Cursor{}, DefaultParams(), nil); len(res.Charges) != 0 || !res.Cursor.Settled.Equal(m(10)) {
		t.Errorf("charging: %+v", res)
	}
	// Over, it is returned, but still waits for its position.
	charge = append(charge, rec(31, 40, nrg(60, ChargingDone)))
	if res := derived(t, charge, Cursor{}, DefaultParams(), nil); len(res.Charges) != 1 || !res.Cursor.Settled.Equal(m(10)) {
		t.Errorf("charge over: %+v", res)
	}
	// Done with the cable connected, it may still resume: the cursor stays before it.
	charge = append(charge, rec(50, 60, nrg(61, ChargingDone)))
	if res := derived(t, charge, Cursor{}, DefaultParams(), nil); len(res.Charges) != 1 || !res.Cursor.Settled.Equal(m(10)) {
		t.Errorf("charge resumable: %+v", res)
	}
	// Past MaxChargePause, it no longer may, though no energy reading tells.
	later := append(slices.Clone(charge), rec(31+24*60, 41+24*60, odo(12400)))
	if res := derived(t, later, Cursor{}, DefaultParams(), nil); len(res.Charges) != 1 || !res.Cursor.Settled.Equal(m(31+24*60)) {
		t.Errorf("charge past its pause: %+v", res)
	}
	// Unplugged, it no longer may.
	charge = append(charge, rec(70, 80, nrg(61, ChargingIdle)))
	if res := derived(t, charge, Cursor{}, DefaultParams(), nil); len(res.Charges) != 1 || !res.Cursor.Settled.Equal(m(70)) {
		t.Errorf("charge settled: %+v", res)
	}
}

// The charge open at the latest reading is given apart, as it stands, under the
// DetectedAt of the charge it becomes once over; an incremental derivation gives the
// same as a rebuild.
func TestChargeInProgress(t *testing.T) {
	start := []Record{
		rec(0, 0, capacity(80)),
		rec(0, 0, loc(home, m(0))),
		rec(0, 10, nrg(50, ChargingIdle)),
		rec(20, 30, charging(51, 7000, AC)),
		rec(31, 40, charging(55, 7000, AC)),
	}
	with := func(rs ...Record) []Record { return append(slices.Clone(start), rs...) }
	open := func(endAfter, endBefore int, endSoC float64, power Value[float64]) Value[ChargeInProgress] {
		return Value[ChargeInProgress]{V: ChargeInProgress{Charge: Charge{
			DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(endAfter), m(endBefore)},
			Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(endSoC), TargetSoC: val(80),
			EnergySoCKWh: val((endSoC - 50) / 100 * 80), EnergyPowerKWh: val(7000 * 20 / 60.0 / 1000),
			Position: Some(home, m(0)),
		}, PowerW: power}, OK: true}
	}
	t.Run("status alone does not confirm power", func(t *testing.T) {
		status := nrg(56, ChargingActive)
		status.Covers &^= FieldPower
		records := with(rec(41, 50, status))
		for _, result := range []Result{derived(t, records, Cursor{}, DefaultParams(), nil), incremental(t, records, DefaultParams())} {
			c := result.InProgress.V
			if !result.InProgress.OK || !c.End.Before.Equal(m(50)) || !c.PowerW.OK || !c.PowerAt.Equal(m(40)) {
				t.Errorf("status at %v, power %v confirmed at %v", c.End.Before, c.PowerW, c.PowerAt)
			}
		}
	})
	tests := []struct {
		name    string
		records []Record
		want    Value[ChargeInProgress]
	}{
		{"charging", start, open(40, 40, 55, val(7000))},
		// Paused (scheduled): still open, its latest reading later than its latest charging.
		{"paused", with(rec(41, 50, pausedAt(56, ChargingScheduled))), open(40, 50, 56, Value[float64]{})},
		{"over", with(rec(41, 41, nrg(60, ChargingDone))), Value[ChargeInProgress]{}},
		{"unplugged", with(rec(41, 41, nrg(60, ChargingIdle))), Value[ChargeInProgress]{}},
		// A rise of the SoC never seen charging is a reconstructed charge, an event.
		{"reconstructed", []Record{rec(0, 10, nrg(50, ChargingIdle)), rec(20, 20, nrg(60, ChargingIdle))}, Value[ChargeInProgress]{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, res := range []Result{derived(t, tt.records, Cursor{}, DefaultParams(), nil), incremental(t, tt.records, DefaultParams())} {
				got := res.InProgress
				if got.OK != tt.want.OK {
					t.Fatalf("in progress %+v, want %+v", got, tt.want)
				}
				if !got.OK {
					continue
				}
				if got.V.PowerW.OK && !got.V.PowerAt.Equal(m(40)) {
					t.Errorf("power confirmed at %v, want %v", got.V.PowerAt, m(40))
				}
				got.V.PowerW.At = time.Time{}
				if got.V.PowerW != tt.want.V.PowerW {
					t.Errorf("power %+v, want %+v", got.V.PowerW, tt.want.V.PowerW)
				}
				checkCharges(t, []Charge{got.V.Charge}, []Charge{tt.want.V.Charge})
			}
		})
	}
	// Over, it is the derived charge of the same DetectedAt.
	res := derived(t, with(rec(41, 41, nrg(60, ChargingDone))), Cursor{}, DefaultParams(), nil)
	if len(res.Charges) != 1 || !res.Charges[0].DetectedAt.Equal(m(20)) {
		t.Errorf("charge over: %+v", res.Charges)
	}
	// Charging again after done, the cable connected, it resumes under the same.
	res = derived(t, with(rec(41, 41, pausedAt(60, ChargingDone)), rec(60, 60, charging(61, 7000, AC))), Cursor{}, DefaultParams(), nil)
	if !res.InProgress.OK || !res.InProgress.V.DetectedAt.Equal(m(20)) || len(res.Charges) != 0 {
		t.Errorf("resumed: in progress %+v, charges %+v", res.InProgress, res.Charges)
	}
}

// pausedAt is an energy reading of a charge stopped, the cable still connected: done,
// or idle as a Polestar says between two runs of a solar charge.
func pausedAt(soc float64, st ChargingStatus) Snapshot {
	s := nrg(soc, st)
	s.Connection = Some(Connected, time.Time{})
	return s
}

// A charge stopped with the cable connected goes on when the vehicle charges again
// (a solar charge), until the cable is disconnected, a trip, a reconstructed
// charge or MaxChargePause.
func TestChargeResumes(t *testing.T) {
	// solar charges at 1.5 kW from minute 20 to 30, stops (st), and again from resume
	// to resume + 29; between, more readings.
	solar := func(st ChargingStatus, resume int, between ...Record) []Record {
		rs := []Record{
			rec(0, 0, capacity(80)),
			rec(0, 0, odo(12400)),
			rec(0, 0, loc(home, m(0))),
			rec(0, 10, nrg(50, ChargingIdle)),
			rec(20, 30, charging(51, 1500, AC)),
			rec(31, 31, pausedAt(52, st)),
		}
		rs = append(rs, between...)
		return append(rs,
			rec(resume, resume+29, charging(53, 1500, AC)),
			rec(resume+30, resume+30, pausedAt(54, ChargingDone)),
		)
	}
	first := 1500 * 10 / 60.0 / 1000
	second := 1500 * 29 / 60.0 / 1000
	one := func(resume int) Charge {
		return Charge{
			DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(resume + 29), m(resume + 30)},
			Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(54), TargetSoC: val(80),
			EnergySoCKWh: val(3.2), EnergyPowerKWh: val(first + second), OdometerKm: val(12400),
			Position: Some(home, m(0)),
			// The runs on either side of the pause, the same SoC change: the first.
			Span: keptSpan(51, 51, first, 10*time.Minute, 10*time.Minute),
		}
	}
	two := func(after, resume int, odometer float64) []Charge {
		return []Charge{
			{
				DetectedAt: m(20), Start: Bounds{m(10), m(20)}, End: Bounds{m(30), m(31)},
				Type: Some(AC, time.Time{}), StartSoC: val(50), EndSoC: val(52), TargetSoC: val(80),
				EnergySoCKWh: val(1.6), EnergyPowerKWh: val(first), OdometerKm: val(12400),
				Position: Some(home, m(0)), Span: keptSpan(51, 51, first, 10*time.Minute, 10*time.Minute),
			},
			{
				DetectedAt: m(resume), Start: Bounds{m(after), m(resume)}, End: Bounds{m(resume + 29), m(resume + 30)},
				Type: Some(AC, time.Time{}), StartSoC: val(52), EndSoC: val(54), TargetSoC: val(80),
				EnergySoCKWh: val(1.6), EnergyPowerKWh: val(second), OdometerKm: val(odometer),
				Position: Some(home, m(0)), Span: keptSpan(53, 53, second, 29*time.Minute, 29*time.Minute),
			},
		}
	}
	night := 16 * 60
	noResume := DefaultParams()
	noResume.MaxChargePause = 0
	noStamps := DefaultParams()
	noStamps.VehicleTimestamps = false
	// stamped gives the charge's last reading the vehicle's timestamp of its status, and
	// the reading that paused it another: a timestamp before its floor narrows nothing.
	stamped := func(rs []Record, pause, end time.Time) []Record {
		rs = slices.Clone(rs)
		for i := range rs {
			if s := &rs[i].Snapshot; s.Covers&FieldCharging != 0 && s.Charging.V != ChargingActive && rs[i].FetchedAt.After(m(30)) {
				s.Charging.At = end
				if rs[i].FetchedAt.Equal(m(31)) {
					s.Charging.At = pause
				}
			}
		}
		return rs
	}
	narrowed := func(c Charge, before time.Time) Charge { c.End.Before = before; return c }
	late := m(night + 29).Add(30 * time.Second)
	tests := []struct {
		name    string
		records []Record
		params  Params
		want    []Charge
	}{
		{name: "idle overnight, connected", records: solar(ChargingIdle, night), want: []Charge{one(night)}},
		{name: "done, connected", records: solar(ChargingDone, 60), want: []Charge{one(60)}},
		{
			name:    "the pause read again",
			records: solar(ChargingIdle, night, rec(300, 600, pausedAt(52, ChargingIdle))),
			want:    []Charge{one(night)},
		},
		{
			name:    "unplugged in between",
			records: solar(ChargingIdle, night, rec(300, 300, nrg(52, ChargingIdle))),
			want:    two(300, night, 12400),
		},
		{
			name:    "the odometer read with the resume",
			records: solar(ChargingIdle, night, rec(night, night, odo(12400))),
			want:    []Charge{one(night)},
		},
		{
			name:    "longer than MaxChargePause",
			records: solar(ChargingIdle, 31+24*60),
			want:    two(31, 31+24*60, 12400),
		},
		{
			// The end narrowed by the reading that ended it, never by the one that paused it.
			name:    "vehicle timestamps",
			records: stamped(solar(ChargingIdle, night), m(30).Add(30*time.Second), late),
			want:    []Charge{narrowed(one(night), late)},
		},
		{
			// The pause stamped before the charge's last reading: out of order, ignored.
			name:    "vehicle timestamps out of order",
			records: stamped(solar(ChargingIdle, night), m(25), late),
			want:    []Charge{narrowed(one(night), late)},
		},
		{
			name:    "vehicle timestamps off",
			records: stamped(solar(ChargingIdle, night), m(30).Add(30*time.Second), late),
			params:  noStamps,
			want:    []Charge{one(night)},
		},
		{name: "MaxChargePause 0", records: solar(ChargingDone, 60), params: noResume, want: two(31, 60, 12400)},
		{
			// Unplugged and driven unseen: the odometer reveals the trip.
			name:    "a trip in between",
			records: solar(ChargingIdle, night, rec(300, 300, odo(12405))),
			want:    two(31, night, 12405),
		},
		{
			name: "a trip seen in between",
			records: solar(ChargingIdle, night,
				rec(0, 0, engine(EngineStopped)),
				rec(300, 300, engine(EngineRunning)),
				rec(310, 310, engine(EngineStopped)),
			),
			want: two(31, night, 12400),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.params
			if p == (Params{}) {
				p = DefaultParams()
			}
			res := derived(t, tt.records, Cursor{}, p, nil)
			checkCharges(t, res.Charges, tt.want)
			trips, charges := deriveIncrementally(t, tt.records, p)
			if !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
				t.Errorf("incremental:\n%+v\n%+v\nrebuild:\n%+v\n%+v", trips, charges, res.Trips, res.Charges)
			}
		})
	}

	// The SoC rising unseen while it may resume is a reconstructed charge, as without
	// the pause: it ends the first, which no longer resumes.
	records := solar(ChargingIdle, night, rec(300, 300, pausedAt(55, ChargingIdle)))
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Charges) != 2 || res.Charges[0].End != (Bounds{m(30), m(31)}) || res.Charges[1].DetectedAt != m(300) {
		t.Errorf("reconstructed in the pause: %+v", res.Charges)
	}
	if trips, charges := deriveIncrementally(t, records, DefaultParams()); !reflect.DeepEqual(trips, res.Trips) || !reflect.DeepEqual(charges, res.Charges) {
		t.Errorf("reconstructed in the pause, incremental:\n%+v\nrebuild:\n%+v", charges, res.Charges)
	}
}

// TestIncrementalMatchesRebuild feeds readings one at a time, as the collector stores
// them (identical readings only advance CheckedAt), derives incrementally after each
// one, and compares with a derivation of the whole history.
func TestIncrementalMatchesRebuild(t *testing.T) {
	type reading struct {
		at   int
		snap Snapshot
	}
	var day []reading
	add := func(at int, s Snapshot) { day = append(day, reading{at, s}) }
	add(0, details(80, "EX30", 2024, true))
	add(0, loc(home, m(0)))
	for i := 0; i <= 600; i += 10 {
		if i == 350 { // the backend reports another capacity, as the EX30's did for months
			add(i, details(66, "EX30", 2024, true))
		}
		soc, e, km := 62.0, EngineStopped, 12400.0
		switch {
		case i >= 60 && i < 100: // driving
			soc, e, km = 62-float64(i-60)/5, EngineRunning, 12400+float64(i-60)
		case i >= 100 && i < 300:
			soc, km = 54, 12440
		case i >= 300 && i < 310: // an unseen trip: only the odometer reveals it
			soc, km = 50, 12460
		case i >= 310 && i < 400: // and still rising before it settled: it went on
			soc, km = 50, 12470
		case i >= 400: // charging
			soc, km = min(50+float64(i-400)/5, 80), 12470
		}
		add(i, engine(e))
		// A temperature that holds two hours: its responses are confirmed, which a trip's
		// mean leaves out.
		add(i, climate(10+float64(i/120), time.Time{}))
		st := ChargingIdle
		if i >= 400 && soc < 80 {
			st = ChargingActive
		} else if i >= 400 {
			st = ChargingDone
		}
		add(i, charging(soc, 7000, AC))
		day[len(day)-1].snap.Charging = Some(st, time.Time{})
		if i%60 == 0 || i == 100 || i == 310 {
			add(i, odo(km))
		}
		if i == 100 {
			add(i, loc(work, m(100)))
		}
		if i == 560 { // read after the charge, which takes it
			add(i, loc(home, m(555)))
		}
	}

	// The catalog knows the EX30 at 80 kWh only.
	net := func(s Snapshot) (float64, bool) { return 64, s.Family.V == "EX30" && s.CapacityKWh.V == 80 }

	var records []Record
	last := map[Field]int{} // index in records of the latest record, by Covers
	var trips []Trip
	var charges []Charge
	var cursor Cursor
	for _, r := range day {
		if i, ok := last[r.snap.Covers]; ok && reflect.DeepEqual(records[i].Snapshot, r.snap) {
			records[i].CheckedAt = m(r.at)
		} else {
			last[r.snap.Covers] = len(records)
			// Two sources, so that the events' sources are compared too.
			source := "volvo"
			if r.snap.Covers == FieldEngine {
				source = "car"
			}
			records = append(records, Record{Source: source, FetchedAt: m(r.at), CheckedAt: m(r.at), Snapshot: r.snap})
		}
		// What the store returns: the records fetched after the cursor, and the latest
		// one of each kind fetched at or before it.
		var since []Record
		latest := map[Field]Record{}
		for _, rc := range records {
			if rc.FetchedAt.After(cursor.From) {
				since = append(since, rc)
			} else {
				latest[rc.Snapshot.Covers] = rc
			}
		}
		for _, rc := range latest {
			since = append(since, rc)
		}
		res := derived(t, since, cursor, DefaultParams(), net)
		trips = append(keepTrips(trips, cursor.Settled), res.Trips...)
		charges = append(keepCharges(charges, cursor.Settled), res.Charges...)
		cursor = res.Cursor
	}

	full := derived(t, records, Cursor{}, DefaultParams(), net)
	if len(full.Trips) != 2 || len(full.Charges) != 1 || !full.Trips[1].Reconstructed {
		t.Fatalf("full derivation: %+v", full)
	}
	if full.Trips[1].End.Before != m(310) {
		t.Errorf("the unseen trip ends %v, not after the odometer rose again", full.Trips[1].End.Before)
	}
	// Each event takes the capacity of the readings that end it: the catalog's before the
	// change, even for the reconstructed trip, which only settles after it.
	netCap := Value[Capacity]{V: Capacity{KWh: 64, Source: CapacityCatalogNet}, OK: true}
	apiCap := Value[Capacity]{V: Capacity{KWh: 66, Source: CapacityAPI}, OK: true}
	if full.Trips[0].Capacity != netCap || full.Trips[1].Capacity != netCap || full.Charges[0].Capacity != apiCap {
		t.Errorf("capacities %+v, %+v, %+v", full.Trips[0].Capacity, full.Trips[1].Capacity, full.Charges[0].Capacity)
	}
	if got := full.Charges[0].Position; got != Some(home, m(555)) {
		t.Errorf("charge at %+v", got)
	}
	if got := full.Trips[0].OutsideTempC; got != val(10) || full.Trips[1].OutsideTempC.OK {
		t.Errorf("outside temperatures %+v, %+v", got, full.Trips[1].OutsideTempC)
	}
	if got := full.Trips[0].Sources; !slices.Equal(got, []string{"car", "volvo"}) {
		t.Errorf("sources %q", got)
	}
	if !reflect.DeepEqual(trips, full.Trips) || !reflect.DeepEqual(charges, full.Charges) {
		t.Errorf("incremental:\n%+v\n%+v\nfull:\n%+v\n%+v", trips, charges, full.Trips, full.Charges)
	}
	if cursor.Settled.IsZero() || cursor.From.After(cursor.Settled) {
		t.Errorf("cursor %+v", cursor)
	}
}

// A reconstructed trip whose odometer rises again before it settles went on: it ends
// after that reading at the earliest, at the vehicle's timestamp of it when trusted; a
// rise after it settled is another trip. A car that pushes its odometer on the way
// without its engine (a BMW) is read so.
func TestReconstructedTripGoesOn(t *testing.T) {
	stamped := func(km float64, at int) Snapshot {
		return Snapshot{Covers: FieldOdometer, OdometerKm: Some(km, m(at))}
	}
	records := []Record{
		rec(0, 0, stamped(100, 0)),
		rec(10, 10, stamped(102, 9)),  // reveals the trip
		rec(13, 13, stamped(104, 12)), // still on the way
		rec(14, 30, stamped(104, 13)), // parked
		rec(40, 40, stamped(106, 39)), // after the settle window: another trip
	}
	for i := range records {
		records[i].Source = "bmw"
	}
	for _, stamps := range []bool{true, false} {
		p := DefaultParams()
		p.VehicleTimestamps = stamps
		res := derived(t, records, Cursor{}, p, nil)
		if len(res.Trips) != 2 {
			t.Fatalf("stamps %v: %d trips: %+v", stamps, len(res.Trips), res.Trips)
		}
		first, second := res.Trips[0], res.Trips[1]
		start, end, end2 := m(10), m(13), m(40)
		if stamps {
			start, end, end2 = m(9), m(12), m(39)
		}
		// It started before the reading that revealed it, and has the sources of its
		// readings: the end it moved to may be a vehicle's timestamp, no reading's.
		if !first.Reconstructed || first.Start.After != m(0) || first.Start.Before != start || first.End.Before != end ||
			first.DistanceKm != val(4) {
			t.Errorf("stamps %v: first trip %+v", stamps, first)
		}
		if !slices.Equal(first.Sources, []string{"bmw"}) || !slices.Equal(second.Sources, []string{"bmw"}) {
			t.Errorf("stamps %v: sources %q, %q", stamps, first.Sources, second.Sources)
		}
		if second.Start.After != m(30) || second.End.Before != end2 || second.DistanceKm != val(2) {
			t.Errorf("stamps %v: second trip %+v", stamps, second)
		}
	}
}

// A reconstructed trip that goes on takes the capacity of the reading that extends it,
// and a position read before that reading was on the way: no arrival, nor a bound of
// its end.
func TestReconstructedTripGoesOnArrival(t *testing.T) {
	stamped := func(km float64, at int) Snapshot {
		return Snapshot{Covers: FieldOdometer, OdometerKm: Some(km, m(at))}
	}
	records := []Record{
		rec(0, 0, stamped(100, 0)),
		rec(0, 0, loc(home, m(0))),
		rec(0, 0, capacity(66)),
		rec(10, 10, stamped(102, 9)), // reveals the trip
		rec(11, 11, loc(work, m(11))),
		rec(11, 11, capacity(70)),
		rec(13, 13, stamped(104, 12)), // still on the way
		rec(14, 30, stamped(104, 13)),
	}
	for _, stamps := range []bool{true, false} {
		p := DefaultParams()
		p.VehicleTimestamps = stamps
		res := derived(t, records, Cursor{}, p, nil)
		if len(res.Trips) != 1 {
			t.Fatalf("stamps %v: %d trips: %+v", stamps, len(res.Trips), res.Trips)
		}
		tr := res.Trips[0]
		end := m(13)
		if stamps {
			end = m(12)
		}
		if tr.End.Before != end || tr.To.OK || tr.Capacity.V.KWh != 70 {
			t.Errorf("stamps %v: ends before %v at %+v, on %+v", stamps, tr.End.Before, tr.To, tr.Capacity)
		}
	}
}

// An event's sources are those of the readings from its start to its end, never of
// the readings before it.
func TestSources(t *testing.T) {
	records := trip()
	for i := range records {
		records[i].Source = "volvo"
	}
	records[0].Source = "phone" // before the trip
	records[7].Source = "car"   // while driving
	res := derived(t, records, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 {
		t.Fatalf("trips %+v", res.Trips)
	}
	if got := res.Trips[0].Sources; !slices.Equal(got, []string{"car", "volvo"}) {
		t.Errorf("sources %q, want car and volvo", got)
	}

	charge := []Record{
		{Source: "volvo", FetchedAt: m(0), CheckedAt: m(10), Snapshot: nrg(50, ChargingIdle)},
		{Source: "volvo", FetchedAt: m(20), CheckedAt: m(30), Snapshot: charging(51, 7000, AC)},
		{Source: "volvo", FetchedAt: m(40), CheckedAt: m(100), Snapshot: nrg(60, ChargingDone)},
	}
	res = derived(t, charge, Cursor{}, DefaultParams(), nil)
	if len(res.Charges) != 1 || !slices.Equal(res.Charges[0].Sources, []string{"volvo"}) {
		t.Errorf("charges %+v", res.Charges)
	}

	// A reconstructed trip whose bounds the arrival timestamp narrows to before the
	// reading that revealed it: no reading lies within them, that one still counts.
	missed := []Record{
		rec(0, 120, engine(EngineStopped)),
		rec(0, 20, nrg(62, ChargingIdle)),
		rec(60, 60, nrg(61, ChargingIdle)),
		rec(0, 60, odo(12400)),
		rec(0, 60, loc(home, m(0))),
		rec(120, 120, odo(12432)),
		rec(120, 120, loc(work, m(100))),
	}
	for i := range missed {
		missed[i].Source = "volvo"
	}
	res = derived(t, missed, Cursor{}, DefaultParams(), nil)
	if len(res.Trips) != 1 || res.Trips[0].End.Before != m(100) || !slices.Equal(res.Trips[0].Sources, []string{"volvo"}) {
		t.Errorf("reconstructed trips %+v", res.Trips)
	}
}

func TestCapacity(t *testing.T) {
	// As the catalog would: a battery electric EX30, of 64 kWh net.
	ex30 := func(s Snapshot) (float64, bool) { return 64, s.Family.V == "EX30" && s.BatteryElectric() }
	net := Value[Capacity]{V: Capacity{KWh: 64, Source: CapacityCatalogNet}, OK: true}
	api := Value[Capacity]{V: Capacity{KWh: 69, Source: CapacityAPI}, OK: true}
	tests := []struct {
		name     string
		details  Snapshot
		source   CapacitySource
		net      NetCapacity
		want     Value[Capacity]
		trip, ch float64 // energies of the trip (62 → 55 %) and of the charge (55 → 75 %)
	}{
		{"the catalog's net capacity", details(69, "EX30", 2024, true), CapacityCatalogNet, ex30, net, 4.48, 12.8},
		{"a variant the catalog does not know", details(69, "EX-SIM", 2026, true), CapacityCatalogNet, ex30, api, 4.83, 13.8},
		{"no catalog", details(69, "EX30", 2024, true), CapacityCatalogNet, nil, api, 4.83, 13.8},
		{"a hybrid", details(69, "EX30", 2024, false), CapacityCatalogNet, ex30, api, 4.83, 13.8},
		{"the API's, by choice", details(69, "EX30", 2024, true), CapacityAPI, ex30, api, 4.83, 13.8},
		// The API's capacity is unknown, not the catalog's.
		{
			"the net capacity without the API's",
			Snapshot{Covers: FieldModel, Family: Some("EX30", time.Time{}), Powertrain: Some(Electric, time.Time{})},
			CapacityCatalogNet, ex30, net, 4.48, 12.8,
		},
		{"no capacity at all", Snapshot{Covers: FieldModel}, CapacityCatalogNet, ex30, Value[Capacity]{}, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records := append(trip(), rec(100, 100, charging(56, 7000, AC)), rec(110, 110, charging(75, 7000, AC)),
				rec(120, 120, nrg(75, ChargingDone)))
			records[0] = rec(0, 0, tt.details)
			p := DefaultParams()
			p.Capacity = tt.source
			res := derived(t, records, Cursor{}, p, tt.net)
			if len(res.Trips) != 1 || len(res.Charges) != 1 {
				t.Fatalf("trips %+v, charges %+v", res.Trips, res.Charges)
			}
			tr, c := res.Trips[0], res.Charges[0]
			if tr.Capacity != tt.want || c.Capacity != tt.want {
				t.Errorf("capacity of the trip %+v, of the charge %+v; want %+v", tr.Capacity, c.Capacity, tt.want)
			}
			roundTrip(&tr)
			if tr.EnergyKWh.V != tt.trip || tr.EnergyKWh.OK != tt.want.OK {
				t.Errorf("energy of the trip %+v, want %v", tr.EnergyKWh, tt.trip)
			}
			if e := c.EnergySoCKWh; float64(int(e.V*1000+0.5))/1000 != tt.ch || e.OK != tt.want.OK {
				t.Errorf("energy of the charge %+v, want %v", e, tt.ch)
			}
		})
	}
}

func keepTrips(ts []Trip, settled time.Time) []Trip {
	var out []Trip
	for _, t := range ts {
		if !t.DetectedAt.After(settled) {
			out = append(out, t)
		}
	}
	return out
}

func keepCharges(cs []Charge, settled time.Time) []Charge {
	var out []Charge
	for _, c := range cs {
		if !c.DetectedAt.After(settled) {
			out = append(out, c)
		}
	}
	return out
}

func TestPointsOrder(t *testing.T) {
	// Same time: the engine before the energy, before the odometer; a confirmation
	// before the next record of the same kind.
	ps := points([]Record{
		rec(10, 10, odo(1)),
		rec(10, 10, nrg(50, ChargingIdle)),
		rec(10, 10, engine(EngineStopped)),
		rec(0, 10, engine(EngineRunning)),
		{Snapshot: Snapshot{}}, // nothing covered: ignored
	})
	var got []Field
	for _, p := range ps {
		got = append(got, p.snap.Covers)
	}
	want := []Field{FieldEngine, FieldEngine, FieldEngine, energyFields, FieldOdometer}
	if !reflect.DeepEqual(got, want) || !ps[1].confirm || ps[2].confirm {
		t.Errorf("order %v, points %+v", got, ps)
	}
	if !sort.SliceIsSorted(ps, func(i, j int) bool { return ps[i].at.Before(ps[j].at) }) {
		t.Error("not sorted by time")
	}
}

// TestDeriveMeasuredEnergy: the energy the vehicle's counter measured over a charge, a
// new session's counted from zero, a session resumed from where it stood.
func TestDeriveMeasuredEnergy(t *testing.T) {
	// counted is a reading with the vehicle's counter.
	counted := func(s Snapshot, kwh float64) Snapshot {
		s.Covers |= FieldEnergyAdded
		s.EnergyAddedKWh = Some(kwh, time.Time{})
		return s
	}
	tests := []struct {
		name    string
		records []Record
		want    Value[float64]
	}{
		{
			// The previous session's count holds until the cable is plugged in again.
			name: "a new session",
			records: []Record{
				rec(0, 10, counted(nrg(50, ChargingIdle), 30)),
				rec(20, 20, counted(charging(51, 11000, AC), 0.2)),
				rec(40, 40, counted(charging(60, 11000, AC), 3.9)),
				rec(60, 60, counted(nrg(65, ChargingDone), 5.7)),
			},
			want: val(5.7),
		},
		{
			// Charging again in the same session: the count goes on from where it stood.
			name: "a session resumed",
			records: []Record{
				rec(0, 10, counted(nrg(50, ChargingScheduled), 4)),
				rec(20, 20, counted(charging(51, 11000, AC), 4.2)),
				rec(40, 40, counted(nrg(60, ChargingDone), 7.5)),
			},
			want: val(3.5),
		},
		{
			// Unplugged before: the charge starts a new session, counted whole, though the
			// first reading has already passed the previous session's count.
			name: "plugged in after a small session",
			records: []Record{
				rec(0, 10, counted(nrg(50, ChargingIdle), 0.2)),
				rec(20, 20, counted(charging(51, 11000, AC), 2)),
				rec(40, 40, counted(nrg(60, ChargingDone), 5)),
			},
			want: val(5),
		},
		{
			// Unplugged before, no count known: counted from zero.
			name: "plugged in, no count before",
			records: []Record{
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 20, counted(charging(51, 11000, AC), 0.5)),
				rec(40, 40, counted(nrg(60, ChargingDone), 4)),
			},
			want: val(4),
		},
		{
			// Plugged in all along, nothing known before the charge: its first reading is
			// the base.
			name: "no count before the charge",
			records: []Record{
				rec(0, 10, nrg(50, ChargingScheduled)),
				rec(20, 20, counted(charging(51, 11000, AC), 0.5)),
				rec(40, 40, counted(nrg(60, ChargingDone), 4)),
			},
			want: val(3.5),
		},
		{
			// Done, then charging again with the cable connected: the same charge, its
			// count going on.
			name: "a charge resumed",
			records: []Record{
				rec(0, 10, counted(nrg(50, ChargingIdle), 12)),
				rec(20, 20, counted(charging(51, 7000, AC), 0.1)),
				rec(40, 40, counted(nrg(55, ChargingDone), 2)),
				rec(100, 100, counted(charging(55, 7000, AC), 2)),
				rec(120, 120, counted(nrg(60, ChargingDone), 4.5)),
			},
			want: val(4.5),
		},
		{
			// A counter that never rose is no measure of 0 kWh: the estimates stand.
			name: "a counter that never rose",
			records: []Record{
				rec(0, 10, counted(nrg(50, ChargingIdle), 0)),
				rec(20, 20, counted(charging(51, 11000, AC), 0)),
				rec(40, 40, counted(nrg(60, ChargingDone), 0)),
			},
		},
		{
			name: "a vehicle without a counter",
			records: []Record{
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(20, 20, charging(51, 11000, AC)),
				rec(40, 40, nrg(60, ChargingDone)),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := derived(t, tt.records, Cursor{}, DefaultParams(), nil)
			if len(res.Charges) != 1 {
				t.Fatalf("%d charges: %+v", len(res.Charges), res.Charges)
			}
			got := res.Charges[0].EnergyMeasuredKWh
			if got.OK != tt.want.OK || math.Abs(got.V-tt.want.V) > 1e-9 {
				t.Errorf("measured %+v, want %+v", got, tt.want)
			}
		})
	}
}

// software is a reading of the vehicle's software version.
func software(v string) Snapshot {
	return Snapshot{Covers: FieldSoftware | FieldSoftwareUpdate, Software: Some(v, time.Time{})}
}

// updating is a reading of version 2026.38.3.1 with an update to 2026.38.3.2 at the status
// given.
func updating(st UpdateStatus) Snapshot {
	s := software("2026.38.3.1")
	s.SoftwareUpdate = Some(SoftwareUpdate{Status: st, Version: "2026.38.3.2"}, time.Time{})
	return s
}

// Each version of the software is reported once, when first read: bounded by the last
// reading of the previous one, the first with none before it. Its installation started
// after the last reading without one in progress, before the first reading of it.
func TestSoftwareVersions(t *testing.T) {
	tests := []struct {
		name    string
		records []Record
		want    []SoftwareVersion
	}{
		{"none", []Record{rec(0, 10, nrg(50, ChargingIdle))}, nil},
		{"independent version and update readings", []Record{
			rec(5, 15, Snapshot{Covers: FieldSoftware, Software: Some("P3.1", time.Time{})}),
			rec(5, 10, Snapshot{Covers: FieldSoftwareUpdate}),
			rec(16, 18, Snapshot{Covers: FieldSoftwareUpdate, SoftwareUpdate: Some(SoftwareUpdate{Status: UpdateInstalling}, time.Time{})}),
			rec(30, 30, Snapshot{Covers: FieldSoftware, Software: Some("P3.2", time.Time{})}),
			rec(30, 30, Snapshot{Covers: FieldSoftwareUpdate}),
		}, []SoftwareVersion{
			{DetectedAt: m(5), Version: "P3.1", Installed: Bounds{Before: m(5)}},
			{DetectedAt: m(30), Version: "P3.2", Installed: Bounds{After: m(15), Before: m(30)}, InstallStarted: Bounds{After: m(10), Before: m(16)}},
		}},
		{"the first", []Record{rec(5, 30, software("2026.38.3.1"))}, []SoftwareVersion{
			{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
		}},
		{
			// Read again unchanged until minute 30: the new one was installed after it.
			"an update",
			[]Record{
				rec(5, 30, software("2026.38.3.1")),
				rec(40, 50, software("2026.38.3.2")),
			},
			[]SoftwareVersion{
				{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
				{DetectedAt: m(40), Version: "2026.38.3.2", Installed: Bounds{After: m(30), Before: m(40)}},
			},
		},
		{
			// Other readings in between change nothing; the same version read again is no
			// new one.
			"the same version again",
			[]Record{
				rec(5, 5, software("2026.38.3.1")),
				rec(10, 10, odo(12400)),
				rec(20, 20, nrg(50, ChargingIdle)),
				rec(60, 60, software("2026.38.3.1")),
				rec(70, 70, odo(12401)),
				rec(90, 90, software("2026.44.1")),
			},
			[]SoftwareVersion{
				{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
				{DetectedAt: m(90), Version: "2026.44.1", Installed: Bounds{After: m(60), Before: m(90)}},
			},
		},
		{
			// Scheduled, then installing from minute 32 to 55 at least, read again as an
			// odometer reading settles the cursor between: the installation keeps it.
			"an installation seen",
			[]Record{
				rec(5, 30, updating(UpdateScheduled)),
				rec(32, 33, updating(UpdateInstalling)),
				rec(34, 34, odo(12400)),
				rec(40, 55, updating(UpdateInstalling)),
				rec(70, 80, software("2026.38.3.2")),
				rec(81, 81, odo(12400)),
			},
			[]SoftwareVersion{
				{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
				{
					DetectedAt: m(70), Version: "2026.38.3.2", Installed: Bounds{After: m(55), Before: m(70)},
					InstallStarted: Bounds{After: m(30), Before: m(32)},
				},
			},
		},
		{
			// An installation given up (back to available) is not the one that brings the
			// version: only the last one counts.
			"an installation given up",
			[]Record{
				rec(5, 30, updating(UpdateAvailable)),
				rec(32, 33, updating(UpdateInstalling)),
				rec(40, 50, updating(UpdateAvailable)),
				rec(60, 61, updating(UpdateInstalling)),
				rec(70, 70, software("2026.38.3.2")),
			},
			[]SoftwareVersion{
				{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
				{
					DetectedAt: m(70), Version: "2026.38.3.2", Installed: Bounds{After: m(61), Before: m(70)},
					InstallStarted: Bounds{After: m(50), Before: m(60)},
				},
			},
		},
		{
			// Installing at the first reading: its start is not bounded, nor told.
			"installing from the first reading",
			[]Record{
				rec(5, 10, updating(UpdateInstalling)),
				rec(20, 20, software("2026.38.3.2")),
			},
			[]SoftwareVersion{
				{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
				{DetectedAt: m(20), Version: "2026.38.3.2", Installed: Bounds{After: m(10), Before: m(20)}},
			},
		},
		{
			// Asleep through it: no reading saw it installing.
			"an installation not seen",
			[]Record{
				rec(5, 30, updating(UpdateScheduled)),
				rec(300, 300, software("2026.38.3.2")),
			},
			[]SoftwareVersion{
				{DetectedAt: m(5), Version: "2026.38.3.1", Installed: Bounds{Before: m(5)}},
				{DetectedAt: m(300), Version: "2026.38.3.2", Installed: Bounds{After: m(30), Before: m(300)}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := derived(t, tt.records, Cursor{}, DefaultParams(), nil)
			if !reflect.DeepEqual(res.Versions, tt.want) {
				t.Errorf("versions:\n got %+v\nwant %+v", res.Versions, tt.want)
			}
			if inc := incremental(t, tt.records, DefaultParams()); !reflect.DeepEqual(inc.Versions, res.Versions) {
				t.Errorf("incremental:\n%+v\nrebuild:\n%+v", inc.Versions, res.Versions)
			}
		})
	}
}

// parked is an energy reading of a parked vehicle: not charging, the cable as given, the
// SoC recorded by the vehicle at its minute.
func parked(soc float64, c Connection, at int) Snapshot {
	return Snapshot{
		Covers: energyFields, SoC: Some(soc, m(at)), Charging: Some(ChargingIdle, m(at)),
		Connection: Some(c, m(at)),
	}
}

// telematics is a reading of the SoC without the cable, as the Polestar ID's GraphQL
// gives it.
func telematics(soc float64, at int) Snapshot {
	return Snapshot{Covers: FieldSoC | FieldCharging, SoC: Some(soc, m(at)), Charging: Some(ChargingIdle, m(at))}
}

// battery is a reading of the cable alone, as the Polestar ID's gRPC gives it apart.
func battery(c Connection, at int) Snapshot {
	return Snapshot{Covers: FieldConnection, Connection: Some(c, m(at))}
}

// charger is another reading of the cable alone, with the power.
func charger(c Connection, at int) Snapshot {
	return Snapshot{Covers: FieldConnection | FieldPower, Connection: Some(c, m(at)), PowerW: Some(0.0, m(at))}
}

func powertrain(p Powertrain) Snapshot {
	return Snapshot{Covers: FieldModel, Powertrain: Some(p, time.Time{})}
}

// A plug-in hybrid's engine raises the SoC while driving (a charge mode, or charge
// sustain): a rise read parked is a charge only when the reading that shows it says the
// cable is connected. A battery electric vehicle, or one whose powertrain is not known
// yet, keeps the rule of the SoC alone.
func TestHybridReconstructedCharges(t *testing.T) {
	charge := func(at int) []Charge {
		return []Charge{{
			DetectedAt: m(at), Reconstructed: true, Start: Bounds{m(60), m(at - 5)}, End: Bounds{m(60), m(at - 5)},
			StartSoC: val(40), EndSoC: val(60), EnergySoCKWh: val(3.6),
		}}
	}
	tests := []struct {
		name    string
		records []Record
		want    []Charge
	}{
		{
			name: "plug-in hybrid, the cable connected",
			records: []Record{
				rec(0, 0, powertrain(PlugInHybrid)),
				rec(0, 60, parked(40, Disconnected, 0)),
				rec(120, 120, parked(60, Connected, 115)),
			},
			want: charge(120),
		},
		{
			name: "plug-in hybrid, the cable disconnected",
			records: []Record{
				rec(0, 0, powertrain(PlugInHybrid)),
				rec(0, 60, parked(40, Disconnected, 0)),
				rec(120, 120, parked(60, Disconnected, 115)),
			},
		},
		{
			name: "plug-in hybrid, the cable not reported",
			records: []Record{
				rec(0, 0, powertrain(PlugInHybrid)),
				rec(0, 60, Snapshot{Covers: energyFields, SoC: Some(40.0, m(0))}),
				rec(120, 120, Snapshot{Covers: energyFields, SoC: Some(60.0, m(115))}),
			},
		},
		{
			// The cable read connected earlier says nothing of the reading that shows the
			// rise.
			name: "plug-in hybrid, the cable connected before, not since",
			records: []Record{
				rec(0, 0, powertrain(PlugInHybrid)),
				rec(0, 60, parked(40, Connected, 0)),
				rec(120, 120, Snapshot{Covers: FieldSoC, SoC: Some(60.0, m(115))}),
			},
		},
		{
			name: "battery electric, the cable disconnected",
			records: []Record{
				rec(0, 0, powertrain(Electric)),
				rec(0, 60, parked(40, Disconnected, 0)),
				rec(120, 120, parked(60, Disconnected, 115)),
			},
			want: charge(120),
		},
		{
			// Until its details are read, a vehicle is taken for an electric one.
			name: "plug-in hybrid read after the rise",
			records: []Record{
				rec(0, 60, parked(40, Disconnected, 0)),
				rec(120, 120, parked(60, Disconnected, 115)),
				rec(130, 130, powertrain(PlugInHybrid)),
			},
			want: charge(120),
		},
		{
			// The engine charging the battery on a trip that was seen: never a charge, for
			// any vehicle.
			name: "plug-in hybrid, a charge mode while driving",
			records: []Record{
				rec(0, 0, powertrain(PlugInHybrid)),
				rec(0, 20, engine(EngineStopped)),
				rec(0, 20, parked(30, Disconnected, 0)),
				rec(0, 20, odo(1550)),
				rec(30, 30, engine(EngineRunning)),
				rec(30, 30, parked(30, Disconnected, 30)),
				rec(40, 40, parked(34, Disconnected, 40)),
				rec(50, 50, parked(38, Disconnected, 50)),
				rec(61, 61, engine(EngineStopped)),
				rec(61, 61, odo(1580)),
				rec(70, 120, parked(38, Disconnected, 70)),
			},
		},
		{
			// A V60's battery held empty by its engine on a 41 km trip: one point up and
			// down, never a charge.
			name: "plug-in hybrid, charge sustain",
			records: []Record{
				rec(0, 0, powertrain(PlugInHybrid)),
				rec(0, 0, engine(EngineRunning)),
				rec(0, 0, parked(3, Disconnected, 0)),
				rec(5, 5, parked(2, Disconnected, 5)),
				rec(10, 10, parked(3, Disconnected, 10)),
				rec(15, 15, parked(2, Disconnected, 15)),
				rec(20, 20, engine(EngineStopped)),
				rec(25, 25, parked(3, Disconnected, 25)),
				rec(35, 90, parked(2, Disconnected, 35)),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records := append([]Record{rec(0, 0, capacity(18))}, tt.records...)
			for _, p := range []Params{DefaultParams(), func() Params { p := DefaultParams(); p.VehicleTimestamps = false; return p }()} {
				want := slices.Clone(tt.want)
				if !p.VehicleTimestamps {
					for i := range want { // the polling bounds alone
						want[i].Start.Before, want[i].End.Before = m(120), m(120)
					}
				}
				got := derived(t, records, Cursor{}, p, nil)
				checkCharges(t, got.Charges, want)
				_, charges := deriveIncrementally(t, records, p)
				checkCharges(t, charges, want)
			}
		})
	}
}

// A battery electric vehicle's SoC rising by a few points between two readings that both
// say the cable is disconnected, a few minutes apart, is its battery estimating its level
// again: no charge. Further apart, by more, or the cable read connected on either side,
// it stays one.
func TestUnpluggedRise(t *testing.T) {
	charge := func(start, at int, startSoC, endSoC float64) []Charge {
		return []Charge{{
			DetectedAt: m(at), Reconstructed: true, Start: Bounds{m(start), m(at)}, End: Bounds{m(start), m(at)},
			StartSoC: val(startSoC), EndSoC: val(endSoC), EnergySoCKWh: val((endSoC - startSoC) * 0.75),
		}}
	}
	tests := []struct {
		name    string
		p       func(*Params)
		records []Record
		want    []Charge
	}{
		{
			// A parked Polestar 2: 65 → 67 % in ten minutes, read again every ten.
			name: "disconnected on both sides, ten minutes apart",
			records: []Record{
				rec(0, 60, parked(65, Disconnected, 0)),
				rec(70, 120, parked(67, Disconnected, 70)),
			},
		},
		{
			name: "disconnected on both sides, ten minutes apart, by more than a few points",
			records: []Record{
				rec(0, 60, parked(40, Disconnected, 0)),
				rec(70, 70, parked(60, Disconnected, 70)),
			},
			want: charge(60, 70, 40, 60),
		},
		{
			name: "disconnected on both sides, half an hour apart",
			records: []Record{
				rec(0, 30, parked(65, Disconnected, 0)),
				rec(60, 60, parked(67, Disconnected, 60)),
			},
			want: charge(30, 60, 65, 67),
		},
		{
			name: "connected before",
			records: []Record{
				rec(0, 60, parked(65, Connected, 0)),
				rec(70, 70, parked(67, Disconnected, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			name: "connected since",
			records: []Record{
				rec(0, 60, parked(65, Disconnected, 0)),
				rec(70, 70, parked(67, Connected, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			// The cable read with an older SoC tells nothing of the one before the rise.
			name: "the cable read before the previous SoC",
			records: []Record{
				rec(0, 0, parked(65, Disconnected, 0)),
				rec(60, 60, Snapshot{Covers: FieldSoC, SoC: Some(65.0, m(60))}),
				rec(70, 70, parked(67, Disconnected, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			// The Polestar ID: the telematics tell the SoC, the gRPC's battery the cable,
			// read right after in the same pass, its response changed with the SoC.
			name: "the cable read apart, right after the rise",
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
				rec(71, 71, battery(Disconnected, 71)),
			},
		},
		{
			name: "the cable read apart, at the same time as the rise",
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
				rec(70, 70, battery(Disconnected, 70)),
			},
		},
		{
			// A response fetched before the rise, checked again after it: an older reading.
			// Only its latest check is kept, which tells not whether one came in time.
			name: "the cable read apart, its response unchanged since before the rise",
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 71, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			// Two responses tell the cable: the older one's latest check comes before the
			// other's, fetched in time.
			name: "the cable read apart, right after an older response checked again",
			p:    func(p *Params) { p.MaxCableDelay = 5 * time.Minute },
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 71, battery(Disconnected, 0)),
				rec(60, 60, charger(Disconnected, 60)),
				rec(70, 70, telematics(67, 70)),
				rec(72, 72, charger(Disconnected, 72)),
			},
		},
		{
			name: "the cable read apart, connected right after the rise",
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
				rec(71, 71, battery(Connected, 71)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			// The gRPC no longer read (not granted, a call failed): an older cable does not
			// stand in for the one of the rise.
			name: "the cable read apart, not read again",
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			name: "the cable read apart, too long after the rise",
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
				rec(72, 72, battery(Disconnected, 72)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			// Derived before the cable comes, the charge made up ends, takes its place and
			// is released; the cursor waits for the cable all the same.
			name: "the cable read apart, after the charge it undoes has ended",
			p:    func(p *Params) { p.MaxCableDelay = 10 * time.Minute },
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 72, telematics(67, 70)),
				rec(73, 73, loc(home, m(73))),
				rec(74, 74, capacity(75)),
				rec(75, 75, battery(Disconnected, 75)),
			},
		},
		{
			name: "the cable read apart, not waited for",
			p:    func(p *Params) { p.MaxCableDelay = 0 },
			records: []Record{
				rec(0, 60, telematics(65, 0)),
				rec(0, 60, battery(Disconnected, 0)),
				rec(70, 70, telematics(67, 70)),
				rec(70, 70, battery(Disconnected, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
		{
			name: "the rule turned off",
			p:    func(p *Params) { p.MinUnpluggedCharge = 0 },
			records: []Record{
				rec(0, 60, parked(65, Disconnected, 0)),
				rec(70, 70, parked(67, Disconnected, 70)),
			},
			want: charge(60, 70, 65, 67),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			if tt.p != nil {
				tt.p(&p)
			}
			records := append([]Record{rec(0, 0, capacity(75)), rec(0, 0, powertrain(Electric))}, tt.records...)
			checkCharges(t, derived(t, records, Cursor{}, p, nil).Charges, tt.want)
			_, charges := deriveIncrementally(t, records, p)
			checkCharges(t, charges, tt.want)
		})
	}
}

// A parked SoC read lower once and back to its level within half an hour is a wrong
// reading, whatever the cable says: no charge. Back above the level, or after longer,
// it stays one.
func TestSoCDip(t *testing.T) {
	charge := func(start, at int, startSoC, endSoC float64) []Charge {
		return []Charge{{
			DetectedAt: m(at), Reconstructed: true, Start: Bounds{m(start), m(at)}, End: Bounds{m(start), m(at)},
			StartSoC: val(startSoC), EndSoC: val(endSoC), EnergySoCKWh: val((endSoC - startSoC) * 0.75),
		}}
	}
	tests := []struct {
		name    string
		p       func(*Params)
		records []Record
		want    []Charge
	}{
		{
			// A parked Polestar 3, its cable connected, read every ten minutes.
			name: "back to its level ten minutes later",
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(10, 10, parked(65, Connected, 10)),
				rec(20, 20, parked(67, Connected, 20)),
			},
		},
		{
			// The level is the last reading of it, not the first.
			name: "back to its level read again before the dip",
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(30, 30, parked(67, Connected, 30)),
				rec(40, 40, parked(65, Connected, 40)),
				rec(50, 50, parked(67, Connected, 50)),
			},
		},
		{
			name: "back below its level",
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(10, 10, parked(64, Connected, 10)),
				rec(20, 20, parked(66, Connected, 20)),
			},
		},
		{
			// After a dip back below its level, a second dip's level is the new one.
			name: "a second dip, then above its level",
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(5, 5, parked(64, Connected, 5)),
				rec(10, 10, parked(66, Connected, 10)),
				rec(15, 15, parked(63, Connected, 15)),
				rec(20, 20, parked(67, Connected, 20)),
			},
			want: charge(15, 20, 63, 67),
		},
		{
			name: "above its level",
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(10, 10, parked(65, Connected, 10)),
				rec(20, 20, parked(70, Connected, 20)),
			},
			want: charge(10, 20, 65, 70),
		},
		{
			name: "back after half an hour",
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(10, 20, parked(65, Connected, 10)),
				rec(30, 30, parked(67, Connected, 30)),
			},
			want: charge(20, 30, 65, 67),
		},
		{
			name: "the rule turned off",
			p:    func(p *Params) { p.MaxSoCDip = 0 },
			records: []Record{
				rec(0, 0, parked(67, Connected, 0)),
				rec(10, 10, parked(65, Connected, 10)),
				rec(20, 20, parked(67, Connected, 20)),
			},
			want: charge(10, 20, 65, 67),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			if tt.p != nil {
				tt.p(&p)
			}
			records := append([]Record{rec(0, 0, capacity(75)), rec(0, 0, powertrain(Electric))}, tt.records...)
			checkCharges(t, derived(t, records, Cursor{}, p, nil).Charges, tt.want)
			_, charges := deriveIncrementally(t, records, p)
			checkCharges(t, charges, tt.want)
		})
	}
}

// climate is a reading of the climate block: the outside temperature, recorded by the
// vehicle at ts.
func climate(outside float64, ts time.Time) Snapshot {
	return Snapshot{Covers: FieldClimate, OutsideTempC: Some(outside, ts), CabinTempC: Some(20.0, ts)}
}

// A trip's outside temperature is the mean of the responses fetched from the reading that
// detected it to its end: each response once, at its fetch, never its confirmation, nor
// a response before the trip or after its end; without one, the latest fetched before.
func TestTripOutsideTemp(t *testing.T) {
	stopped := func(at time.Time) Snapshot {
		s := read(EngineStopped, 12432, work, m(60))
		s.Engine.At = at
		return s
	}
	// withClimate is a Tesla's vehicle_data: the engine, odometer, position and climate
	// in one response.
	withClimate := func(s Snapshot, outside float64) Snapshot {
		c := climate(outside, time.Time{})
		s.Covers |= c.Covers
		s.OutsideTempC, s.CabinTempC = c.OutsideTempC, c.CabinTempC
		return s
	}
	tesla := []Record{
		rec(0, 20, withClimate(read(EngineStopped, 12400, home, m(0)), 2)),
		rec(30, 30, withClimate(read(EngineRunning, 12400, home, m(0)), 10)),
		rec(45, 45, withClimate(read(EngineRunning, 12415, home, m(0)), 12)),
		rec(61, 61, withClimate(stopped(m(58)), 20)),
	}
	noTimestamps := DefaultParams()
	noTimestamps.VehicleTimestamps = false
	tests := []struct {
		name    string
		records []Record
		p       Params
		want    Value[float64]
	}{
		{
			name: "climate read apart, its timestamps out of order",
			records: append(trip(),
				rec(0, 40, climate(5, m(0))),   // fetched before the trip, confirmed during it
				rec(30, 30, climate(9, m(29))), // fetched with the reading that detects it
				rec(45, 50, climate(11, m(20))),
				rec(70, 70, climate(30, m(70))), // after its end
			),
			p:    DefaultParams(),
			want: val(10),
		},
		{
			name:    "a temperature that holds: the response fetched before the trip",
			records: append(trip(), rec(0, 70, climate(5, m(0)))),
			p:       DefaultParams(),
			want:    val(5),
		},
		{
			name: "a response without a temperature before the trip keeps the one before it",
			records: append(trip(),
				rec(0, 0, climate(5, m(0))),
				rec(20, 70, Snapshot{Covers: FieldClimate, CabinTempC: Some(19.0, time.Time{})}),
			),
			p:    DefaultParams(),
			want: val(5),
		},
		{
			name: "a climate without its outside temperature",
			records: append(trip(),
				rec(45, 45, Snapshot{Covers: FieldClimate, CabinTempC: Some(19.0, time.Time{})}),
			),
			p: DefaultParams(),
		},
		{
			name:    "one response tells the engine and the climate, the end narrowed by the vehicle",
			records: tesla,
			p:       DefaultParams(),
			want:    val(11),
		},
		{
			name:    "the same without the vehicle's timestamps: the end is the stop's reading",
			records: tesla,
			p:       noTimestamps,
			want:    val(14),
		},
		{
			name: "a reconstructed trip has none",
			records: []Record{
				rec(0, 0, odo(12400)),
				rec(0, 0, climate(5, time.Time{})),
				rec(60, 60, climate(6, time.Time{})),
				rec(60, 60, odo(12430)),
			},
			p: DefaultParams(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			full := derived(t, tt.records, Cursor{}, tt.p, nil)
			if len(full.Trips) != 1 {
				t.Fatalf("trips %+v", full.Trips)
			}
			if got := full.Trips[0].OutsideTempC; got != tt.want {
				t.Errorf("outside %+v, want %+v", got, tt.want)
			}
			trips, _ := deriveIncrementally(t, tt.records, tt.p)
			if !reflect.DeepEqual(trips, full.Trips) {
				t.Errorf("incremental:\n%+v\nfull:\n%+v", trips, full.Trips)
			}
		})
	}
}

// amps is a reading of a charge's details: its current and phases (phases 0: not
// told), recorded by the vehicle at ts.
func amps(current float64, phases int, ts time.Time) Snapshot {
	s := Snapshot{Covers: FieldChargeDetails, CurrentA: Some(current, ts), VoltageV: Some(230.0, ts)}
	if phases > 0 {
		s.Phases = Some(phases, ts)
	}
	return s
}

// A charge keeps the highest current of the responses fetched from its first reading
// seen charging to its end, and the phases of the latest one with a current: each response
// once, at its fetch, never one before the charge or after its end, nor a current of zero.
func TestChargeCurrent(t *testing.T) {
	// withDetails is a Tesla's charge_state: the energy state and its details in one
	// response.
	withDetails := func(s Snapshot, current float64, phases int) Snapshot {
		d := amps(current, phases, time.Time{})
		s.Covers |= d.Covers
		s.CurrentA, s.VoltageV, s.Phases = d.CurrentA, d.VoltageV, d.Phases
		return s
	}
	base := []Record{
		rec(0, 0, capacity(80)),
		rec(0, 0, engine(EngineStopped)),
		rec(0, 10, nrg(50, ChargingIdle)),
		rec(20, 30, charging(51, 7000, AC)),
		rec(40, 40, charging(60, 7000, AC)),
		rec(50, 50, nrg(70, ChargingDone)),
	}
	with := func(rs ...Record) []Record { return append(slices.Clone(base), rs...) }
	noTimestamps := DefaultParams()
	noTimestamps.VehicleTimestamps = false
	type want struct {
		current Value[float64]
		phases  Value[int]
	}
	phases := func(n int) Value[int] { return Value[int]{V: n, OK: true} }
	tests := []struct {
		name    string
		records []Record
		p       Params
		want    want
	}{
		{
			name: "details read apart, fetched with the start and out of order",
			records: with(
				rec(0, 25, amps(32, 3, m(0))),   // fetched before the charge, confirmed during it
				rec(20, 20, amps(10, 1, m(20))), // fetched with the reading that starts it
				rec(30, 45, amps(16, 3, m(10))), // recorded before the previous one
				rec(45, 45, amps(0, 0, m(45))),  // paused: no current
				rec(60, 60, amps(40, 3, m(60))), // after its end
			),
			p:    DefaultParams(),
			want: want{val(16), phases(3)},
		},
		{
			name: "the phases of the latest reading with a current",
			records: with(
				rec(20, 20, amps(16, 3, time.Time{})),
				rec(40, 40, amps(10, 1, time.Time{})),
			),
			p:    DefaultParams(),
			want: want{val(16), phases(1)},
		},
		{
			name:    "a DC charge tells a current without phases",
			records: with(rec(40, 40, amps(300, 0, time.Time{}))),
			p:       DefaultParams(),
			want:    want{current: val(300)},
		},
		{
			name: "one response tells the energy state and its details",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, withDetails(nrg(50, ChargingIdle), 0, 0)),
				rec(20, 30, withDetails(charging(51, 7000, AC), 16, 3)),
				rec(40, 40, withDetails(charging(60, 11000, AC), 15, 3)),
				rec(50, 50, withDetails(nrg(70, ChargingDone), 0, 0)),
			},
			p:    noTimestamps,
			want: want{val(16), phases(3)},
		},
		{
			name:    "a vehicle that tells none",
			records: base,
			p:       DefaultParams(),
		},
		{
			name: "a reconstructed charge has none",
			records: []Record{
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(10, 10, amps(16, 3, time.Time{})),
				rec(20, 20, nrg(60, ChargingIdle)),
			},
			p: DefaultParams(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			full := derived(t, tt.records, Cursor{}, tt.p, nil)
			if len(full.Charges) != 1 {
				t.Fatalf("charges %+v", full.Charges)
			}
			c := full.Charges[0]
			if c.MaxCurrentA != tt.want.current || c.Phases != tt.want.phases {
				t.Errorf("current %+v, phases %+v, want %+v", c.MaxCurrentA, c.Phases, tt.want)
			}
			_, charges := deriveIncrementally(t, tt.records, tt.p)
			if !reflect.DeepEqual(charges, full.Charges) {
				t.Errorf("incremental:\n%+v\nfull:\n%+v", charges, full.Charges)
			}
		})
	}

	// The charge in progress has them so far.
	res := derived(t, append(slices.Clone(base[:5]), rec(20, 20, amps(16, 3, time.Time{}))), Cursor{}, DefaultParams(), nil)
	if !res.InProgress.OK || res.InProgress.V.MaxCurrentA != val(16) || res.InProgress.V.Phases != phases(3) {
		t.Errorf("in progress %+v", res.InProgress)
	}
}

// A charge's outside temperature is the mean of the responses fetched from the reading
// that detected it to its end: each response once, at its fetch, never its confirmation,
// nor a response before the charge or after its end, and none without one.
func TestChargeOutsideTemp(t *testing.T) {
	// withClimate is a Tesla's vehicle_data: the energy state and the climate in one
	// response.
	withClimate := func(s Snapshot, outside float64) Snapshot {
		c := climate(outside, time.Time{})
		s.Covers |= c.Covers
		s.OutsideTempC, s.CabinTempC = c.OutsideTempC, c.CabinTempC
		return s
	}
	base := []Record{
		rec(0, 0, capacity(80)),
		rec(0, 0, engine(EngineStopped)),
		rec(0, 10, nrg(50, ChargingIdle)),
		rec(20, 30, charging(51, 7000, AC)),
		rec(40, 40, charging(60, 7000, AC)),
		rec(50, 50, nrg(70, ChargingDone)),
	}
	with := func(rs ...Record) []Record { return append(slices.Clone(base), rs...) }
	noTimestamps := DefaultParams()
	noTimestamps.VehicleTimestamps = false
	tests := []struct {
		name    string
		records []Record
		p       Params
		want    Value[float64]
	}{
		{
			name: "read apart, fetched with the start and out of order",
			records: with(
				rec(0, 25, climate(-20, m(0))), // fetched before the charge, confirmed during it
				rec(20, 20, climate(-4, m(20))),
				rec(30, 45, climate(-2, m(10))), // recorded before the previous one
				rec(60, 60, climate(30, m(60))), // after its end
			),
			p:    DefaultParams(),
			want: val(-3),
		},
		{
			name: "one response tells the energy state and the climate",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, withClimate(nrg(50, ChargingIdle), -20)),
				rec(20, 30, withClimate(charging(51, 7000, AC), 4)),
				rec(40, 40, withClimate(charging(60, 7000, AC), 6)),
				rec(50, 50, withClimate(nrg(70, ChargingDone), 8)),
			},
			p:    noTimestamps,
			want: val(6),
		},
		{
			name:    "a vehicle that tells none",
			records: base,
			p:       DefaultParams(),
		},
		{
			name: "a reconstructed charge has none",
			records: []Record{
				rec(0, 10, nrg(50, ChargingIdle)),
				rec(10, 10, climate(5, time.Time{})),
				rec(20, 20, nrg(60, ChargingIdle)),
			},
			p: DefaultParams(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			full := derived(t, tt.records, Cursor{}, tt.p, nil)
			if len(full.Charges) != 1 {
				t.Fatalf("charges %+v", full.Charges)
			}
			if got := full.Charges[0].OutsideTempC; got != tt.want {
				t.Errorf("outside %+v, want %+v", got, tt.want)
			}
			_, charges := deriveIncrementally(t, tt.records, tt.p)
			if !reflect.DeepEqual(charges, full.Charges) {
				t.Errorf("incremental:\n%+v\nfull:\n%+v", charges, full.Charges)
			}
		})
	}
}

// A trip's start state of charge is never one the car measured after the drive started
// (the engine's timestamp) nor after the odometer that bounds a reconstructed trip's
// start: it is the last level measured at or before that time, or absent when none was.
// Without the vehicle's timestamps, the polling order stands as before.
func TestTripStartSoCFromVehicleTimestamps(t *testing.T) {
	engAt := func(e EngineState, at time.Time) Snapshot {
		return Snapshot{Covers: FieldEngine, Engine: Some(e, at)}
	}
	odoAt := func(km float64, at time.Time) Snapshot {
		return Snapshot{Covers: FieldOdometer, OdometerKm: Some(km, at)}
	}
	nrgAt := func(soc float64, st ChargingStatus, at time.Time) Snapshot {
		s := nrg(soc, st)
		s.SoC.At, s.RangeKm.At, s.UsableSoC.At = at, at, at
		s.Charging.At, s.Connection.At, s.TargetSoC.At = at, at, at
		return s
	}
	recAt := func(f, c time.Time, s Snapshot) Record {
		return Record{FetchedAt: f, CheckedAt: c, Snapshot: s}
	}
	noTimestamps := func(p *Params) { p.VehicleTimestamps = false }

	// Observed trip: parked at minute 0 (42 %), drive starts at minute 10 and is first
	// read at minute 80 with the battery fetched 200 ms before the engine.
	observedBase := []Record{
		rec(0, 0, capacity(80)),
		rec(0, 0, engAt(EngineStopped, m(0))),
		rec(0, 0, odoAt(1000, m(0))),
		rec(0, 0, loc(home, m(0))),
		rec(0, 0, nrgAt(42, ChargingIdle, m(0))),
		recAt(m(80), m(80), nrgAt(33, ChargingIdle, m(80))),
		recAt(m(80).Add(200*time.Millisecond), m(80).Add(200*time.Millisecond), engAt(EngineRunning, m(10))),
		rec(81, 81, engAt(EngineStopped, m(81))),
		rec(81, 81, odoAt(1043, m(81))),
		rec(81, 81, loc(work, m(81))),
	}

	// Reconstructed trip: parked at minute 0 (74 %), battery drops to 72 % at minute 118
	// (fetched at 119), old odometer confirmed unchanged at 120, new odometer stamped 118
	// fetched at 123.
	reconstructedBase := []Record{
		rec(0, 0, capacity(80)),
		rec(0, 120, odoAt(1000, m(0))),
		rec(0, 0, loc(home, m(0))),
		rec(0, 0, nrgAt(74, ChargingIdle, m(0))),
		rec(119, 119, nrgAt(72, ChargingIdle, m(118))),
		rec(123, 123, odoAt(1016, m(118))),
		rec(123, 123, loc(work, m(118))),
	}

	tests := []struct {
		name          string
		records       []Record
		params        func(*Params)
		reconstructed bool
		startSoC      Value[float64]
		startRange    Value[float64]
		endSoC        Value[float64]
		energy        Value[float64]
	}{
		{
			name:       "observed: battery fetched before driving takes level measured before engine",
			records:    observedBase,
			startSoC:   Some(42.0, m(0)),
			startRange: Some(168.0, m(0)),
			endSoC:     Some(33.0, m(80)),
			energy:     val((42 - 33) * 0.8),
		},
		{
			name: "observed: picks latest level measured at or before engine start",
			records: append(slices.Clone(observedBase[:5]),
				append([]Record{rec(5, 5, nrgAt(40, ChargingIdle, m(5)))}, observedBase[5:]...)...,
			),
			startSoC:   Some(40.0, m(5)),
			startRange: Some(160.0, m(5)),
			endSoC:     Some(33.0, m(80)),
			energy:     val((40 - 33) * 0.8),
		},
		{
			name:    "observed: no level measured before engine start leaves start SoC absent",
			records: slices.Concat(observedBase[:4], observedBase[5:]),
			endSoC:  Some(33.0, m(80)),
		},
		{
			name:       "observed: vehicle timestamps ignored keeps polling order",
			records:    observedBase,
			params:     noTimestamps,
			startSoC:   Some(33.0, m(80)),
			startRange: Some(132.0, m(80)),
			endSoC:     Some(33.0, m(80)),
			energy:     val(0),
		},
		{
			name: "observed: source without vehicle timestamps keeps polling order",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 0, engine(EngineStopped)),
				rec(0, 0, odo(1000)),
				rec(0, 0, loc(home, time.Time{})),
				rec(0, 0, nrg(42, ChargingIdle)),
				recAt(m(80), m(80), nrg(33, ChargingIdle)),
				recAt(m(80).Add(200*time.Millisecond), m(80).Add(200*time.Millisecond), engine(EngineRunning)),
				rec(81, 81, engine(EngineStopped)),
				rec(81, 81, odo(1043)),
				rec(81, 81, loc(work, time.Time{})),
			},
			startSoC:   val(33),
			startRange: val(132),
			endSoC:     val(33),
			energy:     val(0),
		},
		{
			name:          "reconstructed: stale odometer confirmation takes level measured before old odometer",
			records:       reconstructedBase,
			reconstructed: true,
			startSoC:      Some(74.0, m(0)),
			startRange:    Some(296.0, m(0)),
			endSoC:        Some(72.0, m(118)),
			energy:        val((74 - 72) * 0.8),
		},
		{
			name:          "reconstructed: no level measured before old odometer leaves start SoC absent",
			records:       slices.Concat(reconstructedBase[:3], reconstructedBase[4:]),
			reconstructed: true,
			endSoC:        Some(72.0, m(118)),
		},
		{
			name: "reconstructed: frozen source takes level measured before old odometer",
			records: func() []Record {
				rs := slices.Clone(reconstructedBase)
				// New odometer stamped after the check; MayFreeze still bounds start by old odometer.
				rs[5] = rec(123, 123, odoAt(1016, m(122)))
				for i := range rs {
					rs[i].MayFreeze = true
				}
				return rs
			}(),
			reconstructed: true,
			startSoC:      Some(74.0, m(0)),
			startRange:    Some(296.0, m(0)),
			endSoC:        Some(72.0, m(118)),
			energy:        val((74 - 72) * 0.8),
		},
		{
			name:          "reconstructed: vehicle timestamps ignored keeps polling order",
			records:       reconstructedBase,
			params:        noTimestamps,
			reconstructed: true,
			startSoC:      Some(72.0, m(118)),
			startRange:    Some(288.0, m(118)),
			endSoC:        Some(72.0, m(118)),
			energy:        val(0),
		},
		{
			name: "observed: out-of-order engine timestamp before asleep floor keeps polling-order SoC",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 10, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineStopped, m(0)),
					OdometerKm: Some(100.0, m(0)),
					Position:   Some(home, m(0)),
				}),
				rec(0, 10, nrgAt(62, ChargingIdle, m(0))),
				rec(20, 400, sleep(Asleep)),
				rec(410, 410, nrgAt(61, ChargingIdle, m(410))),
				// Engine running fetched at 420 but stamped 390 (< asleep floor 400):
				// rejected by narrow and must not discard 61% @ 410 for 62% @ 0.
				rec(420, 420, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineRunning, m(390)),
					OdometerKm: Some(101.0, m(420)),
					Position:   Some(home, m(420)),
				}),
				rec(431, 431, nrgAt(55, ChargingIdle, m(431))),
				rec(431, 431, Snapshot{
					Covers:     FieldEngine | FieldOdometer | FieldPosition,
					Engine:     Some(EngineStopped, m(431)),
					OdometerKm: Some(105.0, m(431)),
					Position:   Some(work, m(431)),
				}),
			},
			startSoC:   Some(61.0, m(410)),
			startRange: Some(244.0, m(410)),
			endSoC:     Some(55.0, m(431)),
			energy:     val((61 - 55) * 0.8),
		},
		{
			name: "observed: trip-meter-only odometer row keeps prior SoC history",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 0, engAt(EngineStopped, m(0))),
				rec(0, 0, Snapshot{
					Covers:      FieldOdometer | FieldTripMeter,
					OdometerKm:  Some(1000.0, m(0)),
					TripMeterKm: Some(12.0, m(0)),
				}),
				rec(0, 0, loc(home, m(0))),
				rec(0, 0, nrgAt(42, ChargingIdle, m(0))),
				// A newer SoC arrives before an unrelated trip-meter-only odometer row
				// (same OdometerKm = 1000); socHistory and Cursor.From must retain 42% @ 0.
				rec(4, 4, nrgAt(41, ChargingIdle, m(15))),
				rec(6, 6, Snapshot{
					Covers:      FieldOdometer | FieldTripMeter,
					OdometerKm:  Some(1000.0, m(0)),
					TripMeterKm: Some(0.0, m(6)),
				}),
				recAt(m(80), m(80), nrgAt(33, ChargingIdle, m(80))),
				recAt(m(80).Add(200*time.Millisecond), m(80).Add(200*time.Millisecond), engAt(EngineRunning, m(10))),
				rec(81, 81, engAt(EngineStopped, m(81))),
				rec(81, 81, odoAt(1043, m(81))),
				rec(81, 81, loc(work, m(81))),
			},
			startSoC:   Some(42.0, m(0)),
			startRange: Some(168.0, m(0)),
			endSoC:     Some(33.0, m(80)),
			energy:     val((42 - 33) * 0.8),
		},
		{
			name: "reconstructed: trip-meter-only odometer row on frozen source keeps prior SoC history",
			records: func() []Record {
				rs := []Record{
					rec(0, 0, capacity(80)),
					rec(0, 0, Snapshot{
						Covers:      FieldOdometer | FieldTripMeter,
						OdometerKm:  Some(1000.0, m(0)),
						TripMeterKm: Some(12.0, m(0)),
					}),
					rec(0, 0, loc(home, m(0))),
					rec(0, 0, nrgAt(74, ChargingIdle, m(0))),
					rec(119, 119, nrgAt(72, ChargingIdle, m(118))),
					// New row because TripMeterKm reset while OdometerKm stayed at 1000.
					rec(120, 120, Snapshot{
						Covers:      FieldOdometer | FieldTripMeter,
						OdometerKm:  Some(1000.0, m(0)),
						TripMeterKm: Some(0.0, m(120)),
					}),
					rec(123, 123, odoAt(1016, m(122))),
					rec(123, 123, loc(work, m(122))),
				}
				for i := range rs {
					rs[i].MayFreeze = true
				}
				return rs
			}(),
			reconstructed: true,
			startSoC:      Some(74.0, m(0)),
			startRange:    Some(296.0, m(0)),
			endSoC:        Some(72.0, m(118)),
			energy:        val((74 - 72) * 0.8),
		},
		{
			name: "observed: eligible SoC in same record as engine is selected when prior SoC is newer",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 0, engAt(EngineStopped, m(0))),
				rec(0, 0, odoAt(1000, m(0))),
				rec(0, 0, loc(home, m(0))),
				// Prior SoC was measured at 80 (after engine start 15); the combined record
				// at 90 carries Engine@15 together with SoC 42@5, which is eligible.
				rec(80, 80, nrgAt(41, ChargingIdle, m(80))),
				rec(90, 90, joined(engAt(EngineRunning, m(15)), nrgAt(42, ChargingIdle, m(5)))),
				rec(95, 95, engAt(EngineStopped, m(95))),
				rec(95, 95, odoAt(1020, m(95))),
				rec(95, 95, loc(work, m(95))),
			},
			startSoC:   Some(42.0, m(5)),
			startRange: Some(168.0, m(5)),
			endSoC:     Some(41.0, m(80)),
			energy:     val((42 - 41) * 0.8),
		},
		{
			name: "reconstructed: parked charge before unseen drive keeps post-charge SoC",
			records: []Record{
				rec(0, 0, capacity(80)),
				rec(0, 120, odoAt(1000, m(0))),
				rec(0, 0, loc(home, m(0))),
				rec(0, 0, nrgAt(40, ChargingIdle, m(0))),
				rec(30, 30, nrgAt(55, ChargingActive, m(30))),
				rec(90, 90, nrgAt(80, ChargingDone, m(90))),
				rec(150, 150, nrgAt(74, ChargingIdle, m(150))),
				rec(150, 150, odoAt(1020, m(150))),
				rec(150, 150, loc(work, m(150))),
			},
			reconstructed: true,
			startSoC:      Some(80.0, m(90)),
			startRange:    Some(320.0, m(90)),
			endSoC:        Some(74.0, m(150)),
			energy:        val((80 - 74) * 0.8),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			if tt.params != nil {
				tt.params(&p)
			}
			full := derived(t, tt.records, Cursor{}, p, nil)
			if len(full.Trips) != 1 {
				t.Fatalf("trips %+v, want 1", full.Trips)
			}
			tr := full.Trips[0]
			if tr.Reconstructed != tt.reconstructed {
				t.Errorf("reconstructed %v, want %v", tr.Reconstructed, tt.reconstructed)
			}
			if tr.StartSoC != tt.startSoC || tr.StartRangeKm != tt.startRange {
				t.Errorf("start SoC %+v, range %+v; want %+v, %+v", tr.StartSoC, tr.StartRangeKm, tt.startSoC, tt.startRange)
			}
			if tr.EndSoC != tt.endSoC {
				t.Errorf("end SoC %+v, want %+v", tr.EndSoC, tt.endSoC)
			}
			if tr.EnergyKWh.OK != tt.energy.OK || (tt.energy.OK && math.Abs(tr.EnergyKWh.V-tt.energy.V) > 1e-9) {
				t.Errorf("energy %+v, want %+v", tr.EnergyKWh, tt.energy)
			}
			trips, charges := deriveIncrementally(t, tt.records, p)
			if !reflect.DeepEqual(trips, full.Trips) || !reflect.DeepEqual(charges, full.Charges) {
				t.Errorf("incremental:\n%+v\n%+v\nfull:\n%+v\n%+v", trips, charges, full.Trips, full.Charges)
			}
		})
	}
}

// TestParkedCursorFromBounded checks that a parked vehicle polled repeatedly in a single
// response (odometer unchanged, engine stopped, SoC and range) keeps Cursor.From near
// the latest record instead of growing the replay window over days, while incremental
// derivation and full rebuild still agree—including on a trip after the parked period.
func TestParkedCursorFromBounded(t *testing.T) {
	const (
		step    = 10 * time.Minute
		parkEnd = 72 * time.Hour
	)
	atRec := func(at time.Time, s Snapshot) Record {
		return Record{FetchedAt: at, CheckedAt: at, Snapshot: s}
	}
	parked := func(stamp func(time.Time) time.Time, dropSoC bool) []Record {
		rs := []Record{rec(0, 0, capacity(80))}
		for d := time.Duration(0); d <= parkEnd; d += step {
			at := t0.Add(d)
			st := stamp(at)
			soc := 80.0
			if dropSoC {
				soc -= float64(d / (24 * time.Hour))
			}
			rs = append(rs, atRec(at, Snapshot{
				Covers:     FieldOdometer | FieldEngine | FieldSoC | FieldRange | FieldPosition,
				OdometerKm: Some(1000.0, st),
				Engine:     Some(EngineStopped, st),
				SoC:        Some(soc, st),
				RangeKm:    Some(soc*4, st),
				Position:   Some(home, st),
			}))
		}
		return rs
	}
	parkedAt := func(d time.Duration, odo, soc float64, pos Position) Record {
		at := t0.Add(d)
		return atRec(at, Snapshot{
			Covers:     FieldOdometer | FieldEngine | FieldSoC | FieldRange | FieldPosition,
			OdometerKm: Some(odo, at),
			Engine:     Some(EngineStopped, at),
			SoC:        Some(soc, at),
			RangeKm:    Some(soc*4, at),
			Position:   Some(pos, at),
		})
	}

	tests := []struct {
		name     string
		records  []Record
		wantFrom time.Time
		wantTrip Value[float64] // expected StartSoC when a trip follows
	}{
		{
			name:     "parked 3 days with advancing timestamps",
			records:  parked(func(at time.Time) time.Time { return at }, true),
			wantFrom: t0.Add(parkEnd - step),
		},
		{
			name:     "parked 3 days with repeated timestamps",
			records:  parked(func(time.Time) time.Time { return t0 }, false),
			wantFrom: t0.Add(parkEnd - step),
		},
		{
			name:     "parked 3 days undated",
			records:  parked(func(time.Time) time.Time { return time.Time{} }, true),
			wantFrom: t0.Add(parkEnd - step),
		},
		{
			name: "late observed trip after 3 days parked",
			records: append(
				parked(func(at time.Time) time.Time { return at }, true),
				// 72h had SoC 77% @ 72h; drive starts at 72h+5m, SoC read at 72h+25m before engine ON arrives at 72h+30m.
				atRec(t0.Add(parkEnd+25*time.Minute), Snapshot{
					Covers:  FieldSoC | FieldRange,
					SoC:     Some(71.0, t0.Add(parkEnd+25*time.Minute)),
					RangeKm: Some(284.0, t0.Add(parkEnd+25*time.Minute)),
				}),
				atRec(t0.Add(parkEnd+30*time.Minute), Snapshot{
					Covers: FieldEngine,
					Engine: Some(EngineRunning, t0.Add(parkEnd+5*time.Minute)),
				}),
				parkedAt(parkEnd+35*time.Minute, 1030, 71, work),
				// Past settle window so the cursor advances after the trip too.
				parkedAt(parkEnd+60*time.Minute, 1030, 71, work),
				parkedAt(parkEnd+70*time.Minute, 1030, 71, work),
			),
			wantFrom: t0.Add(parkEnd + 60*time.Minute),
			wantTrip: Some(77.0, t0.Add(parkEnd)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			full := derived(t, tt.records, Cursor{}, p, nil)
			if !full.Cursor.From.Equal(tt.wantFrom) {
				t.Errorf("Cursor.From = %v, want %v", full.Cursor.From, tt.wantFrom)
			}
			if tt.wantTrip.OK {
				if len(full.Trips) != 1 || full.Trips[0].StartSoC != tt.wantTrip {
					t.Fatalf("trips %+v, want 1 with StartSoC %+v", full.Trips, tt.wantTrip)
				}
			} else if len(full.Trips) != 0 {
				t.Fatalf("trips %+v, want 0", full.Trips)
			}
			inc := incremental(t, tt.records, p)
			if !reflect.DeepEqual(inc.Trips, full.Trips) || !reflect.DeepEqual(inc.Charges, full.Charges) {
				t.Errorf("incremental:\n%+v\n%+v\nfull:\n%+v\n%+v", inc.Trips, inc.Charges, full.Trips, full.Charges)
			}
			if inc.Cursor != full.Cursor {
				t.Errorf("incremental cursor %+v, full %+v", inc.Cursor, full.Cursor)
			}
		})
	}
}

// derived returns Derive's result on records, and checks on the way that every event it
// derives has a source when every reading has one: the store refuses an event without
// (trips.sources, charges.sources, refuels.sources), and fails the vehicle's whole derivation with it.
// The check derives again a copy whose readings without a source get one, so that the
// result returned, and what the tests expect of it, stay those of records.
func derived(t *testing.T, records []Record, from Cursor, p Params, net NetCapacity) Result {
	t.Helper()
	sourced := slices.Clone(records)
	for i := range sourced {
		if sourced[i].Source == "" {
			sourced[i].Source = "test"
		}
	}
	res := Derive(sourced, from, p, net)
	for _, tr := range res.Trips {
		if len(tr.Sources) == 0 {
			t.Errorf("trip detected at %v has no source", tr.DetectedAt)
		}
	}
	for _, c := range res.Charges {
		if len(c.Sources) == 0 {
			t.Errorf("charge detected at %v has no source", c.DetectedAt)
		}
	}
	for _, r := range res.Refuels {
		if len(r.Sources) == 0 {
			t.Errorf("refuel detected at %v has no source", r.DetectedAt)
		}
	}
	return Derive(records, from, p, net)
}

func TestIndependentSoftwarePolls(t *testing.T) {
	version := func(v string) Snapshot { return Snapshot{Covers: FieldSoftware, Software: Some(v, time.Time{})} }
	idle := Snapshot{Covers: FieldSoftwareUpdate}
	installing := Snapshot{Covers: FieldSoftwareUpdate, SoftwareUpdate: Some(SoftwareUpdate{Status: UpdateInstalling, Version: "P3.2"}, time.Time{})}
	completed := Snapshot{Covers: FieldSoftwareUpdate, SoftwareCompleted: Some("P3.2", time.Time{})}
	for _, tt := range []struct {
		name    string
		next    Snapshot
		version string
		want    Bounds
	}{
		{"OTA first", installing, "P3.2", Bounds{After: m(5), Before: m(66)}},
		{"completion before version", completed, "P3.2", Bounds{After: m(5), Before: m(66)}},
		{"different version", completed, "P3.3", Bounds{}},
		{"aborted", idle, "P3.2", Bounds{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			records := []Record{
				rec(5, 5, idle), rec(65, 65, version("P3.1")),
				rec(66, 66, installing), rec(70, 70, tt.next),
				rec(75, 75, odo(12400)), rec(80, 80, odo(12400)),
				rec(125, 125, version(tt.version)),
			}
			if tt.next.SoftwareCompleted.OK {
				records = append(records, rec(77, 77, idle))
			}
			for _, res := range []Result{derived(t, records, Cursor{}, DefaultParams(), nil), incremental(t, records, DefaultParams())} {
				if len(res.Versions) != 2 || res.Versions[1].InstallStarted != tt.want {
					t.Errorf("versions: %+v", res.Versions)
				}
			}
		})
	}
	records := []Record{
		rec(1, 1, version("P3.1")), rec(5, 5, idle), rec(66, 66, installing),
		rec(125, 125, version("P3.1")), rec(130, 130, odo(12400)), rec(140, 140, odo(12400)),
	}
	if c := incremental(t, records, DefaultParams()).Cursor; c.Settled.Before(m(130)) {
		t.Errorf("missing OTA blocked settlement: %+v", c)
	}
}
