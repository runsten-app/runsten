package core

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"
)

var station = Position{Lat: 45.7702, Lon: 4.8801}

// tankAt is a reading of the tank's level, told by the vehicle at minute at.
func tankAt(litres float64, at int) Snapshot {
	return Snapshot{Covers: FieldFuel, FuelL: Some(litres, m(at))}
}

// useAt is what the vehicle tells with its trip meter, at minute at: the meter, its
// average and the range left on the fuel.
func useAt(meterKm, average, rangeKm float64, at int) Snapshot {
	return Snapshot{
		Covers:      FieldTripMeter | FieldConsumption | FieldFuelUse,
		TripMeterKm: Some(meterKm, m(at)), ConsumptionLPer100km: Some(average, m(at)), FuelRangeKm: Some(rangeKm, m(at)),
	}
}

func odoAt(km float64, at int) Snapshot {
	return Snapshot{Covers: FieldOdometer, OdometerKm: Some(km, m(at))}
}

// lateGauge is a refuel at a station, 3 minutes between two drives, whose level the
// vehicle tells only at the end of the second: at the start of it, 14 l still, but the
// range of a full tank. As an XC90 did.
func lateGauge() []Record {
	return []Record{
		rec(0, 0, powertrain(PlugInHybrid)),
		rec(0, 0, tankAt(20, 0)),
		rec(0, 0, useAt(0, 0, 250, 0)),
		rec(0, 0, odoAt(1000, 0)),
		rec(0, 0, loc(home, m(0))),
		// Driven to the station: stopped at minute 60, 80 km further.
		rec(62, 62, useAt(80, 7.5, 170, 60)),
		rec(62, 62, odoAt(1080, 60)),
		rec(62, 62, loc(station, m(60))),
		rec(62, 62, tankAt(14, 60)),
		// Filled, then started at minute 63.
		rec(65, 65, useAt(80, 7.5, 860, 63)),
		rec(65, 65, tankAt(14.1, 63)),
		// At work at minute 140, 65 km further.
		rec(141, 141, useAt(145, 7.8, 790, 140)),
		rec(141, 141, odoAt(1145, 140)),
		rec(141, 141, loc(work, m(140))),
		rec(141, 141, tankAt(65.6, 140)),
		rec(200, 200, useAt(145, 7.8, 790, 140)),
	}
}

// The cases a refuel must hold in, each derived in one go and reading by reading.
func TestRefuels(t *testing.T) {
	without := func(rs []Record, f Field) []Record {
		var out []Record
		for _, r := range rs {
			if r.Snapshot.Covers&f == 0 {
				out = append(out, r)
			}
		}
		return out
	}
	edit := func(rs []Record, f func(*Snapshot)) []Record {
		for i := range rs {
			f(&rs[i].Snapshot)
		}
		return rs
	}
	secondLater := func(s Snapshot) Snapshot {
		s.TripMeterKm.At, s.OdometerKm.At = s.TripMeterKm.At.Add(time.Second), s.OdometerKm.At.Add(time.Second)
		return s
	}
	atStation := Refuel{
		DetectedAt: m(141), Filled: Bounds{m(60), m(63)}, LevelBeforeL: 14.1, LevelAfterL: 65.6,
		BurnedL: val(5.31), Position: Some(station, m(60)), OdometerKm: Some(1080.0, m(60)),
	}
	tests := []struct {
		name    string
		records []Record
		params  func(*Params)
		want    []Refuel
	}{
		{name: "the level late by a drive", records: lateGauge(), want: []Refuel{atStation}},
		{
			// The level told at the pump already: nothing was burned since the reading before.
			name: "the level told at once",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(5, 5, useAt(10, 7, 700, 4)), rec(5, 5, tankAt(61, 4)),
			},
			want: []Refuel{{
				DetectedAt: m(5), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0), Position: Some(station, m(0)),
			}},
		},
		{
			// Driven off since: the place is the one it was filled at.
			name: "a position dated just after the start",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(5, 5, useAt(10, 7, 700, 4)), rec(5, 5, loc(work, m(4).Add(30*time.Second))), rec(5, 5, tankAt(61, 4)),
			},
			want: []Refuel{{
				DetectedAt: m(5), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0), Position: Some(station, m(0)),
			}},
		},
		{
			// Neither the range nor a parked car: somewhere between the two levels.
			name:    "no range, and driven",
			records: edit(lateGauge(), func(s *Snapshot) { s.FuelRangeKm = Value[float64]{} }),
			want: []Refuel{{
				DetectedAt: m(141), Filled: Bounds{m(60), m(140)}, LevelBeforeL: 14.1, LevelAfterL: 65.6,
				BurnedL: val(5.31), OdometerKm: Some(1145.0, m(140)),
			}},
		},
		{
			name: "no range, but parked throughout",
			records: []Record{
				rec(0, 0, useAt(10, 7, 0, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(5, 5, useAt(10.4, 7, 0, 4)), rec(5, 5, tankAt(61, 4)),
			},
			want: []Refuel{{
				DetectedAt: m(5), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0.028), Position: Some(station, m(0)),
			}},
		},
		{
			// The range rises with the driving too, by less than the litres would give.
			name: "a range that rises too little tells no stop",
			records: edit(lateGauge(), func(s *Snapshot) {
				if s.FuelRangeKm.OK && s.FuelRangeKm.V > 200 && s.TripMeterKm.V > 0 {
					s.FuelRangeKm.V = 400
				}
			}),
			want: []Refuel{{
				DetectedAt: m(141), Filled: Bounds{m(60), m(140)}, LevelBeforeL: 14.1, LevelAfterL: 65.6,
				BurnedL: val(5.31), OdometerKm: Some(1145.0, m(140)),
			}},
		},
		{
			name:    "no trip meter at all",
			records: without(lateGauge(), FieldFuelUse),
			want: []Refuel{{
				DetectedAt: m(141), Filled: Bounds{m(63), m(140)}, LevelBeforeL: 14.1, LevelAfterL: 65.6,
				OdometerKm: Some(1145.0, m(140)),
			}},
		},
		{
			// The meter starts again from zero after hours parked: what the first counted
			// after the old level is lost with it, the rest is not.
			name: "a trip meter started again",
			records: []Record{
				rec(0, 0, useAt(100, 8, 90, 0)), rec(0, 0, tankAt(8, 0)), rec(0, 0, loc(station, m(0))),
				rec(5, 5, useAt(100, 8, 700, 4)), rec(5, 5, tankAt(8, 4)),
				rec(600, 600, useAt(20, 6, 680, 599)), rec(600, 600, tankAt(66, 599)),
			},
			want: []Refuel{{
				DetectedAt: m(600), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 8, LevelAfterL: 66,
				BurnedL: val(1.2), Position: Some(station, m(0)),
			}},
		},
		{
			// The level is read before the trip meter as recent as it: waited for.
			name: "the trip meter read after the level",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(70, 70, tankAt(61, 60)),
				rec(90, 90, useAt(10, 7, 700, 60)), rec(90, 90, engine(EngineStopped)),
				rec(300, 300, useAt(50, 7, 660, 299)),
			},
			want: []Refuel{{
				DetectedAt: m(70), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0), Position: Some(station, m(0)),
			}},
		},
		{
			// Past the wait, a trip meter changes nothing.
			name: "the trip meter read too late",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(70, 70, tankAt(61, 60)),
				rec(195, 195, useAt(10, 7, 700, 60)),
			},
			want: []Refuel{{DetectedAt: m(70), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 9, LevelAfterL: 61}},
		},
		{
			// The vehicle dates its position a moment before its trip meter, in one upload.
			name: "a position dated just before the trip meter",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0).Add(-3*time.Second))),
				rec(5, 5, useAt(10, 7, 700, 4)), rec(5, 5, tankAt(61, 4)),
			},
			want: []Refuel{{
				DetectedAt: m(5), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0), Position: Some(station, m(0).Add(-3*time.Second)),
			}},
		},
		{
			// The trip meter as recent as the old level is read after it: what was burned
			// before it is in the old level already. The average's rounding takes some back.
			name: "the old level read before its trip meter",
			records: []Record{
				rec(0, 0, useAt(10, 7, 200, 0)), rec(1, 1, useAt(10, 7, 200, 1)), rec(40, 40, tankAt(9, 38)),
				rec(41, 41, secondLater(useAt(100, 7.1, 100, 38))), rec(41, 41, loc(station, m(38))),
				rec(45, 45, useAt(100.5, 7, 700, 44)), rec(45, 45, tankAt(61, 44)),
			},
			want: []Refuel{{
				DetectedAt: m(45), Filled: Bounds{m(38).Add(time.Second), m(44)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0), Position: Some(station, m(38)),
			}},
		},
		{
			// The first trip meter past the level tells the jump, and burned more since.
			name: "the trip meter dated after the level",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(5, 5, tankAt(61, 4)), rec(20, 20, useAt(10.9, 8, 690, 19)),
			},
			want: []Refuel{{
				DetectedAt: m(5), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61, Position: Some(station, m(0)),
			}},
		},
		{
			// A range recomputed on the way, or two refuels: nothing tells at which stop.
			name: "two rises of the range, driven between",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(20, 0)), rec(0, 0, loc(home, m(0))),
				rec(30, 30, useAt(40, 7, 460, 29)), rec(30, 30, tankAt(18, 29)), rec(30, 30, loc(station, m(29))),
				rec(35, 35, useAt(40, 7, 900, 34)), rec(35, 35, tankAt(18, 34)),
				rec(90, 90, useAt(80, 7, 1200, 89)), rec(90, 90, tankAt(66, 89)), rec(90, 90, loc(work, m(89))),
			},
			want: []Refuel{{
				DetectedAt: m(90), Filled: Bounds{m(29), m(89)}, LevelBeforeL: 18, LevelAfterL: 66, BurnedL: val(2.8),
			}},
		},
		{
			name: "two rises of the range at one stop",
			records: []Record{
				rec(0, 0, useAt(40, 7, 100, 0)), rec(0, 9, tankAt(18, 0)), rec(0, 0, loc(station, m(0))),
				rec(5, 5, useAt(40, 7, 460, 4)), rec(9, 9, useAt(40, 7, 900, 8)),
				rec(90, 90, useAt(80, 7, 860, 89)), rec(90, 90, tankAt(66, 89)), rec(90, 90, loc(work, m(89))),
			},
			want: []Refuel{{
				DetectedAt: m(90), Filled: Bounds{m(0), m(8)}, LevelBeforeL: 18, LevelAfterL: 66,
				BurnedL: val(2.8), Position: Some(station, m(0)),
			}},
		},
		{
			// Resumed between the refuel and the level that tells it.
			name: "resumed after the trip meter that jumped",
			records: append(lateGauge(), rec(66, 66, odoAt(1080, 63)), rec(66, 66, engine(EngineStopped)),
				rec(67, 67, odoAt(1080, 66)), rec(68, 68, odoAt(1080, 67))),
			want: []Refuel{func() Refuel { r := atStation; r.OdometerKm = Some(1080.0, m(63)); return r }()},
		},
		{
			// Read again on the way, unchanged or repeated, each time with a later trip meter:
			// the jump is behind them. Resumed before the new level.
			name: "an old level read all the drive long",
			records: append(lateGauge()[:10:10], append([]Record{
				rec(65, 101, tankAt(14.1, 63)), rec(101, 101, useAt(110, 7.7, 830, 100)),
				rec(131, 131, useAt(135, 7.8, 800, 130)), rec(131, 131, tankAt(14.1, 63)),
				rec(132, 132, odoAt(1080, 63)), rec(132, 132, engine(EngineStopped)), rec(133, 133, odoAt(1080, 66)), rec(134, 134, odoAt(1080, 67)),
			}, lateGauge()[11:]...)...),
			want: []Refuel{func() Refuel { r := atStation; r.OdometerKm = Some(1080.0, m(63)); return r }()},
		},
		{
			// Two weeks of the same old level: only what is read since is looked at.
			name: "an old level read for weeks",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 15*24*60, tankAt(9, 0)), rec(5, 5, useAt(10, 7, 700, 4)),
				rec(15*24*60, 15*24*60, useAt(11, 7, 700, 15*24*60)),
				rec(15*24*60+5, 15*24*60+5, useAt(11, 7, 700, 15*24*60+4)), rec(15*24*60+5, 15*24*60+5, tankAt(61, 15*24*60+4)),
			},
			want: []Refuel{{
				DetectedAt: m(15*24*60 + 5), Filled: Bounds{m(4), m(15*24*60 + 4)}, LevelBeforeL: 9, LevelAfterL: 61, BurnedL: val(0),
			}},
		},
		{
			// A level corrected under the date it had is another level, and one refuel.
			name: "a level that rises under its date",
			records: []Record{
				rec(0, 0, useAt(10, 7, 0, 0)), rec(0, 0, tankAt(9, 0)), rec(5, 5, tankAt(61, 0)), rec(9, 9, tankAt(61, 0)), rec(12, 12, tankAt(61, 11)),
			},
			want: []Refuel{{DetectedAt: m(5), Filled: Bounds{m(0), m(0)}, LevelBeforeL: 9, LevelAfterL: 61}},
		},
		{
			name: "a vehicle whose clock is ahead",
			records: []Record{
				rec(0, 0, useAt(10, 7, 0, 30)), rec(0, 0, tankAt(9, 30)), rec(10, 10, useAt(10, 7, 0, 40)), rec(10, 10, tankAt(61, 40)),
			},
			want: []Refuel{{DetectedAt: m(10), Filled: Bounds{m(10), m(40)}, LevelBeforeL: 9, LevelAfterL: 61, BurnedL: val(0)}},
		},
		{
			// Nothing read after the trip meter of the level's upload changes the refuel.
			name: "a trip meter dated just before the level, and more read later",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, odoAt(1000, 0)),
				rec(70, 70, tankAt(61, 60)), rec(90, 90, useAt(10, 7, 700, 59)), rec(110, 110, odoAt(1000, 30)),
			},
			want: []Refuel{{
				DetectedAt: m(70), Filled: Bounds{m(0), m(59)}, LevelBeforeL: 9, LevelAfterL: 61, BurnedL: val(0), OdometerKm: Some(1000.0, m(0)),
			}},
		},
		{
			name: "a range that rises after the level",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(5, 5, secondLater(useAt(10, 7, 100, 3))),
				rec(7, 7, useAt(10, 7, 700, 6)), rec(7, 7, tankAt(61, 4)),
			},
			want: []Refuel{{DetectedAt: m(7), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61, BurnedL: val(0)}},
		},
		{
			name: "the trip meter dated a second after its level",
			records: edit(lateGauge(), func(s *Snapshot) {
				if s.TripMeterKm.OK {
					s.TripMeterKm.At = s.TripMeterKm.At.Add(time.Second)
				}
			}),
			want: []Refuel{func() Refuel {
				r := atStation
				r.Filled = Bounds{m(60).Add(time.Second), m(63).Add(time.Second)}
				return r
			}()},
		},
		{
			// A level dated before what was read before it: no time runs backwards.
			name: "a level dated too early",
			records: []Record{
				rec(0, 0, useAt(10, 7, 0, 0)), rec(0, 0, tankAt(9, 0)), rec(62, 62, useAt(20, 7, 0, 60)), rec(62, 62, tankAt(9, 59)),
				rec(90, 90, useAt(20, 7, 0, 60)), rec(90, 90, tankAt(61, -5)),
			},
			want: []Refuel{{DetectedAt: m(90), Filled: Bounds{m(-5), m(-5)}, LevelBeforeL: 9, LevelAfterL: 61}},
		},
		{
			// The meter starts again and passes what it held: the odometer tells.
			name: "a trip meter started again and gone further",
			records: []Record{
				rec(0, 0, useAt(14, 7, 0, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(600, 600, useAt(14.3, 6, 0, 599)), rec(600, 600, tankAt(61, 599)), rec(600, 600, loc(home, m(599))),
				rec(600, 600, secondLater(odoAt(1014, 599))),
			},
			want: []Refuel{{
				DetectedAt: m(600), Filled: Bounds{m(0), m(599)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0.858), OdometerKm: Some(1000.0, m(0)),
			}},
		},
		{
			name: "a trip meter started again and gone just as far",
			records: []Record{
				rec(0, 0, useAt(14, 7, 0, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(600, 600, useAt(14, 6, 0, 599)), rec(600, 600, tankAt(61, 599)), rec(600, 600, loc(home, m(599))),
				rec(600, 600, odoAt(1015, 599)),
			},
			want: []Refuel{{
				DetectedAt: m(600), Filled: Bounds{m(0), m(599)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0.84), OdometerKm: Some(1015.0, m(599)),
			}},
		},
		{
			// Read twice on the way home: the odometer and the position moved, the trip meter
			// tells the drive once ended. No drive ended before the range jumped.
			name: "the jump read on the next drive",
			records: []Record{
				rec(0, 0, useAt(14, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(60, 60, useAt(14, 7, 700, 59)), rec(60, 60, odoAt(1043, 59)), rec(60, 60, loc(work, m(59))),
				rec(70, 70, useAt(14, 7, 690, 69)), rec(70, 70, odoAt(1055, 69)), rec(70, 70, loc(work, m(69))),
				rec(100, 100, useAt(80, 6, 650, 99)), rec(100, 100, tankAt(57, 99)), rec(100, 100, odoAt(1080, 99)), rec(100, 100, loc(home, m(99))),
			},
			want: []Refuel{{
				DetectedAt: m(100), Filled: Bounds{m(0), m(59)}, LevelBeforeL: 9, LevelAfterL: 57,
				BurnedL: val(4.8), Position: Some(station, m(0)), OdometerKm: Some(1000.0, m(0)),
			}},
		},
		{
			// 12 km by the odometer: neither the 10 the meter gained nor the 910 it holds.
			name: "a trip meter the odometer does not bear out",
			records: []Record{
				rec(0, 0, useAt(900, 8, 0, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, odoAt(1000, 0)),
				rec(60, 60, useAt(910, 8, 0, 59)), rec(60, 60, tankAt(60, 59)), rec(60, 60, odoAt(1012, 59)),
			},
			want: []Refuel{{
				DetectedAt: m(60), Filled: Bounds{m(0), m(59)}, LevelBeforeL: 10, LevelAfterL: 60, OdometerKm: Some(1012.0, m(59)),
			}},
		},
		{
			// The old level is read on a drive: the odometer is ahead of the trip meter then, which
			// tells all of the drive at its end.
			name: "a trip meter that gained more than the odometer",
			records: []Record{
				rec(0, 0, useAt(14, 7, 0, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, odoAt(1043, 0)),
				rec(60, 60, useAt(80, 6, 0, 59)), rec(60, 60, tankAt(56, 59)), rec(60, 60, odoAt(1080, 59)),
			},
			want: []Refuel{{
				DetectedAt: m(60), Filled: Bounds{m(0), m(59)}, LevelBeforeL: 10, LevelAfterL: 56, BurnedL: val(3.82), OdometerKm: Some(1080.0, m(59)),
			}},
		},
		{
			// The trip meter tells no drive yet, the odometer does, and no range tells whether
			// the tank was filled before it or on the way.
			name: "no range, and read on the next drive",
			records: []Record{
				rec(0, 0, useAt(14, 7, 0, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, loc(home, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(60, 60, useAt(14, 7, 0, 60)), rec(60, 60, tankAt(60, 60)), rec(60, 60, loc(work, m(60))), rec(60, 60, odoAt(1043, 60)),
			},
			want: []Refuel{{
				DetectedAt: m(60), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 10, LevelAfterL: 60, OdometerKm: Some(1043.0, m(60)),
			}},
		},
		{
			name: "no range and no odometer, and read on the next drive",
			records: []Record{
				rec(0, 0, useAt(14, 7, 0, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, loc(home, m(0))),
				rec(60, 60, useAt(14, 7, 0, 60)), rec(60, 60, tankAt(60, 60)), rec(60, 60, loc(work, m(60))),
			},
			want: []Refuel{{DetectedAt: m(60), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 10, LevelAfterL: 60}},
		},
		{
			// As above, but the range jumped: filled before the drive, whose fuel no meter tells yet.
			name: "the jump and the level read on the next drive",
			records: []Record{
				rec(0, 0, useAt(14, 7, 100, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, loc(home, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(60, 60, useAt(14, 7, 700, 60)), rec(60, 60, tankAt(60, 60)), rec(60, 60, loc(work, m(60))), rec(60, 60, odoAt(1043, 60)),
			},
			want: []Refuel{{
				DetectedAt: m(60), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 10, LevelAfterL: 60,
				Position: Some(home, m(0)), OdometerKm: Some(1000.0, m(0)),
			}},
		},
		{
			name: "the jump and the level read on the next drive, no odometer",
			records: []Record{
				rec(0, 0, useAt(14, 7, 100, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, loc(home, m(0))),
				rec(60, 60, useAt(14, 7, 700, 60)), rec(60, 60, tankAt(60, 60)), rec(60, 60, loc(work, m(60))),
			},
			want: []Refuel{{
				DetectedAt: m(60), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 10, LevelAfterL: 60, Position: Some(home, m(0)),
			}},
		},
		{
			// The range rose twice on one drive: filled before it, or on the way.
			name: "two rises of the range on the next drive",
			records: []Record{
				rec(0, 0, useAt(14, 7, 100, 0)), rec(0, 0, tankAt(10, 0)), rec(0, 0, loc(home, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(30, 30, useAt(14, 7, 400, 30)), rec(30, 30, odoAt(1020, 30)), rec(30, 30, loc(station, m(30))),
				rec(60, 60, useAt(14, 7, 700, 60)), rec(60, 60, tankAt(60, 60)), rec(60, 60, loc(work, m(60))), rec(60, 60, odoAt(1043, 60)),
			},
			want: []Refuel{{
				DetectedAt: m(60), Filled: Bounds{m(0), m(60)}, LevelBeforeL: 10, LevelAfterL: 60, OdometerKm: Some(1043.0, m(60)),
			}},
		},
		{
			name: "a trip meter started again more than once",
			records: []Record{
				rec(0, 0, useAt(0.2, 7, 0, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))), rec(0, 0, odoAt(1000, 0)),
				rec(600, 600, useAt(0.7, 6, 0, 599)), rec(600, 600, tankAt(61, 599)), rec(600, 600, loc(home, m(599))),
				rec(600, 600, odoAt(1040, 599)),
			},
			want: []Refuel{{
				DetectedAt: m(600), Filled: Bounds{m(0), m(599)}, LevelBeforeL: 9, LevelAfterL: 61,
				OdometerKm: Some(1040.0, m(599)),
			}},
		},
		{
			name: "a gauge that wavers",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)),
				rec(60, 60, useAt(30, 7, 420, 59)), rec(60, 60, tankAt(13.9, 59)),
			},
		},
		{
			// An electric car may answer a tank all the same.
			name:    "an electric car",
			records: append(lateGauge()[1:], rec(0, 0, powertrain(Electric))),
		},
		{
			name: "a level that disappears for a while",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(0, 0, loc(station, m(0))),
				rec(3, 3, Snapshot{Covers: FieldFuel}),
				rec(5, 5, useAt(10, 7, 700, 4)), rec(5, 5, tankAt(61, 4)),
			},
			want: []Refuel{{
				DetectedAt: m(5), Filled: Bounds{m(0), m(4)}, LevelBeforeL: 9, LevelAfterL: 61,
				BurnedL: val(0), Position: Some(station, m(0)),
			}},
		},
		{
			name: "a level too old to compare to",
			records: []Record{
				rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)),
				rec(15*24*60, 15*24*60, useAt(900, 7, 700, 15*24*60)), rec(15*24*60, 15*24*60, tankAt(61, 15*24*60)),
			},
		},
		{
			name: "two refuels in a day",
			records: append(lateGauge(),
				rec(400, 400, useAt(645, 7, 40, 399)), rec(400, 400, tankAt(6, 399)), rec(400, 400, loc(home, m(399))),
				rec(410, 410, useAt(645, 7, 750, 409)), rec(410, 410, tankAt(66, 409))),
			want: []Refuel{atStation, {
				DetectedAt: m(410), Filled: Bounds{m(399), m(409)}, LevelBeforeL: 6, LevelAfterL: 66,
				BurnedL: val(0), Position: Some(home, m(399)), OdometerKm: Some(1145.0, m(140)),
			}},
		},
		{
			name:    "vehicle timestamps ignored",
			records: lateGauge(),
			params:  func(p *Params) { p.VehicleTimestamps = false },
			want: []Refuel{{
				DetectedAt: m(141), Filled: Bounds{m(62), m(65)}, LevelBeforeL: 14.1, LevelAfterL: 65.6,
				BurnedL: val(5.31), Position: Some(station, m(62)), OdometerKm: Some(1080.0, m(62)),
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			if tt.params != nil {
				tt.params(&p)
			}
			full := derived(t, tt.records, Cursor{}, p, nil).Refuels
			if inc := incremental(t, tt.records, p).Refuels; !reflect.DeepEqual(inc, full) {
				t.Errorf("incremental:\n%+v\nrebuild:\n%+v", inc, full)
			}
			for i := range full {
				full[i].BurnedL.V = math.Round(full[i].BurnedL.V*1000) / 1000
			}
			if !reflect.DeepEqual(full, tt.want) {
				t.Errorf("got  %+v\nwant %+v", full, tt.want)
			}
		})
	}
}

// What was put in is the level's rise and what was burned while it was late, when known.
func TestRefuelLitres(t *testing.T) {
	r := Refuel{LevelBeforeL: 14, LevelAfterL: 65.6}
	if got := r.Litres(); math.Abs(got-51.6) > 1e-9 {
		t.Errorf("burned unknown: %v l", got)
	}
	r.BurnedL = val(5.2)
	if got := r.Litres(); math.Abs(got-56.8) > 1e-9 {
		t.Errorf("burned known: %v l", got)
	}
}

// A vehicle that no longer tells its tank's level must not make every derivation replay
// its history since, nor one whose level is read, or read again unchanged for weeks, keep
// the replay from moving on.
func TestFuelCursorBounded(t *testing.T) {
	const day = 24 * 60
	parked := func(level func(at int) Snapshot) []Record {
		rs := []Record{rec(0, 0, engine(EngineStopped)), rec(0, 0, useAt(10, 7, 500, 0)), rec(1, 1, tankAt(40, 1))}
		for at := 6 * 60; at <= 20*day; at += 6 * 60 {
			rs = append(rs, rec(at, at, useAt(10, 7, 500, at)), rec(at, at, odoAt(1000, at)))
			if level != nil {
				rs = append(rs, rec(at, at, level(at)))
			}
		}
		return rs
	}
	for _, tt := range []struct {
		name   string
		level  func(at int) Snapshot
		replay time.Duration
	}{
		{"level no longer told", nil, 24 * time.Hour},
		{"level read", func(at int) Snapshot { return tankAt(40, at) }, 24 * time.Hour},
		{"level unchanged", func(int) Snapshot { return tankAt(40, 1) }, DefaultParams().MaxLevelAge},
	} {
		c := Derive(parked(tt.level), Cursor{}, DefaultParams(), nil).Cursor
		if c.Settled.Before(m(19*day)) || c.Settled.Sub(c.From) > tt.replay {
			t.Errorf("%s: settled %v, replays from %v", tt.name, c.Settled, c.From)
		}
	}
}

// A refuel waits for the trip meter as recent as its level: until then the cursor stays
// before it, so that the reading that completes it is derived with it.
func TestRefuelAwaited(t *testing.T) {
	records := []Record{
		rec(0, 0, engine(EngineStopped)), rec(0, 0, odoAt(1000, 0)),
		rec(0, 0, useAt(10, 7, 100, 0)), rec(0, 0, tankAt(9, 0)), rec(10, 10, odoAt(1000, 10)),
		rec(70, 70, tankAt(61, 60)), rec(80, 80, odoAt(1000, 80)), rec(85, 85, odoAt(1000, 85)),
	}
	res := Derive(records, Cursor{}, DefaultParams(), nil)
	if len(res.Refuels) != 1 || !res.Cursor.Settled.Before(m(70)) {
		t.Fatalf("awaiting: %+v, settled %v", res.Refuels, res.Cursor.Settled)
	}
	early := useAt(10, 7, 700, 60) // dated a second before the level
	early.TripMeterKm.At = early.TripMeterKm.At.Add(-time.Second)
	if c := Derive(append(slices.Clone(records), rec(90, 90, early), rec(91, 91, odoAt(1000, 91)), rec(92, 92, odoAt(1000, 92))),
		Cursor{}, DefaultParams(), nil).Cursor; c.Settled.Before(m(90)) {
		t.Errorf("completed by a trip meter a second older, yet settled at %v only", c.Settled)
	}
	done := append(slices.Clone(records), rec(90, 90, useAt(10, 7, 700, 61)), rec(91, 91, odoAt(1000, 91)), rec(92, 92, odoAt(1000, 92)))
	if c := Derive(done, Cursor{}, DefaultParams(), nil).Cursor; c.Settled.Before(m(90)) {
		t.Errorf("completed, yet settled at %v only", c.Settled)
	}
}

// A source that dates nothing tells the same level again when its response is unchanged.
func TestLevelAgain(t *testing.T) {
	dated, undated := Snapshot{FuelL: Some(14.0, m(0))}, Snapshot{FuelL: val(14)}
	tests := []struct {
		name  string
		pt    point
		level Value[float64]
		want  bool
	}{
		{"the first level", point{snap: dated}, Value[float64]{}, false},
		{"repeated under its date", point{snap: dated}, dated.FuelL, true},
		{"the same litres, later", point{snap: dated}, Some(14.0, m(-5)), false},
		{"undated, another response", point{snap: undated}, undated.FuelL, false},
		{"undated, read again", point{snap: undated, confirm: true}, undated.FuelL, true},
	}
	for _, tt := range tests {
		if got := tt.pt.again(tt.level); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}
