package core

import (
	"reflect"
	"testing"
)

func TestDistanceCatchesUpWhileCharging(t *testing.T) {
	t.Parallel()
	km := func(at int, v float64) Snapshot { s := odo(v); s.OdometerKm.At = m(at); return s }
	level := func(at int, v float64, status ChargingStatus) Snapshot {
		s := nrg(v, status)
		s.Charging.At, s.Connection.At, s.SoC.At = m(at), m(at), m(at)
		return s
	}
	for _, tc := range []struct {
		name                                     string
		combined, stale, moved, noClock, missing bool
		done, late, twice                        bool
	}{
		{name: "separate feeds"},
		{name: "completed charge", done: true},
		{name: "late idle reading between the last two", late: true},
		{name: "two charges without driving", twice: true},
		{name: "one upload", combined: true},
		{name: "old position fetched after unplug", stale: true},
		{name: "already elsewhere", moved: true},
		{name: "untrusted clock", noClock: true},
		{name: "missing departure level", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []Record{
				rec(0, 0, km(0, 100)),
				rec(0, 0, loc(home, m(0))),
			}
			if !tc.missing {
				rows = append(rows, rec(1, 1, level(0, 70, ChargingIdle)))
			}
			rows = append(rows, rec(31, 31, km(30, 100)),
				rec(32, 32, level(30, 60, ChargingIdle)))
			if tc.late {
				for _, r := range []struct {
					read, at int
					soc      float64
				}{{33, 20, 61}, {34, 30, 60}} {
					idle := km(r.at, 100)
					idle.merge(level(r.at, r.soc, ChargingIdle))
					rows = append(rows, rec(r.read, r.read, idle))
				}
			}
			rows = append(rows,
				rec(36, 36, km(35, 100)),
				rec(37, 37, level(35, 62, ChargingActive)))
			update := km(40, 120)
			pos := loc(work, m(40))
			active := level(40, 64, ChargingActive)
			if tc.combined {
				update.merge(pos)
				update.merge(active)
			} else {
				rows = append(rows, rec(41, 41, pos),
					rec(41, 41, active))
			}
			end := loc(work, m(90))
			if tc.stale {
				end.Position.At = m(85)
			}
			if tc.moved {
				end.Position.V = home
			}
			rows = append(rows, rec(42, 42, update))
			charges := 1
			if tc.twice {
				charges++
				rows = append(rows, rec(61, 61, level(60, 70, ChargingIdle)), rec(62, 62, loc(work, m(60))),
					rec(71, 71, km(70, 120)), rec(72, 72, level(70, 72, ChargingActive)), rec(73, 73, loc(work, m(70))))
			}
			unplug := level(90, 80, ChargingIdle)
			if tc.done {
				unplug.Charging.V = ChargingDone
			}
			rows = append(rows,
				rec(86, 86, level(85, 79, ChargingActive)),
				rec(91, 91, unplug),
				rec(92, 92, end),
				rec(111, 111, capacity(50)),
				rec(121, 121, km(120, 130)),
				rec(122, 122, level(120, 75, ChargingIdle)),
				rec(123, 123, loc(home, m(120))))
			for i := range rows {
				rows[i].MayFreeze = true
			}
			p := DefaultParams()
			p.VehicleTimestamps = !tc.noClock
			got := derived(t, rows, Cursor{}, p, nil)
			if len(got.Trips) != 2 || len(got.Charges) != charges {
				t.Fatalf("events: %d trips, %d charges", len(got.Trips), len(got.Charges))
			}
			in, out := got.Trips[0], got.Trips[1]
			if tc.noClock {
				if in.Start.After.Equal(m(0)) || out.Start.After.Equal(m(90)) {
					t.Fatal("used untrusted vehicle clock")
				}
			} else {
				if tc.missing || tc.late {
					if in.StartSoC.OK {
						t.Error("used an in-charge departure level")
					}
				} else if !in.Start.After.Equal(m(0)) || !in.End.Before.Equal(m(30)) || in.StartSoC.V != 70 || in.EndSoC.V != 60 {
					t.Errorf("inbound: %v %v %v %v", in.Start.After, in.End.Before, in.StartSoC, in.EndSoC)
				}
				if tc.stale || tc.moved {
					if out.StartSoC.OK {
						t.Error("assumed departure from an unconfirmed unplug location")
					}
				} else if !out.Start.After.Equal(m(90)) || out.StartSoC.V != 80 || out.EndSoC.V != 75 {
					t.Errorf("outbound: %v %v %v", out.Start.After, out.StartSoC, out.EndSoC)
				}
			}
			replay := incremental(t, rows, p)
			if !reflect.DeepEqual(replay.Trips, got.Trips) || !reflect.DeepEqual(replay.Charges, got.Charges) {
				t.Error("incremental differs from rebuild")
			}
		})
	}
}
