package core

import (
	"reflect"
	"testing"
	"time"
)

func TestCompletes(t *testing.T) {
	at := func(hm string) time.Time {
		v, err := time.Parse("15:04", hm)
		if err != nil {
			t.Fatal(err)
		}
		return time.Date(2026, 12, 1, v.Hour(), v.Minute(), 0, 0, time.UTC)
	}
	// Parked at 08:00, seen driving at 08:10, parked again at 08:40, seen so at 08:50.
	derived := Trip{Start: Bounds{After: at("08:00"), Before: at("08:10")}, End: Bounds{After: at("08:40"), Before: at("08:50")}}
	next := Trip{Start: Bounds{After: at("08:50"), Before: at("09:00")}, End: Bounds{After: at("09:20"), Before: at("09:30")}}
	imported := func(from, to string) CompletingTrip {
		return CompletingTrip{Source: "aaos_logging", SourceID: from, Start: at(from), End: at(to)}
	}
	for _, tt := range []struct {
		name string
		trip Trip
		c    CompletingTrip
		want bool
	}{
		{name: "within its bounds", trip: derived, c: imported("08:04", "08:44"), want: true},
		{name: "a short stop's half", trip: derived, c: imported("08:04", "08:15"), want: true},
		{name: "a clock a few minutes off", trip: derived, c: imported("07:57", "08:52"), want: true},
		{name: "starting too early", trip: derived, c: imported("07:54", "08:44")},
		{name: "ending too late", trip: derived, c: imported("08:04", "08:56")},
		{name: "its middle out of the bounds", trip: derived, c: imported("08:47", "08:55")},
		{name: "the next trip", trip: derived, c: imported("09:10", "09:30")},
		{name: "ending before it starts", trip: derived, c: imported("08:30", "08:20")},
		// Parked at 08:50 between two trips: its middle on that reading is the next one's.
		{name: "its middle on the reading it ends at", trip: derived, c: imported("08:49", "08:51")},
		{name: "its middle on the reading it starts at", trip: next, c: imported("08:49", "08:51"), want: true},
		{name: "a reconstructed trip", trip: Trip{Reconstructed: true, Start: derived.Start, End: derived.End}, c: imported("08:04", "08:44"), want: true},
		{name: "an imported trip", trip: Trip{Import: Some(Import{Source: "aximote"}, at("09:00")), Start: derived.Start, End: derived.End}, c: imported("08:04", "08:44")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Completes(tt.trip, tt.c); got != tt.want {
				t.Errorf("Completes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompleteTrips(t *testing.T) {
	h := func(hour, minute int) time.Time { return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC) }
	trips := []Trip{
		{Sources: []string{"polestar"}, Start: Bounds{After: h(8, 0), Before: h(8, 10)}, End: Bounds{After: h(8, 40), Before: h(8, 50)}},
		{Sources: []string{"polestar"}, Start: Bounds{After: h(12, 0), Before: h(12, 10)}, End: Bounds{After: h(12, 30), Before: h(12, 40)}},
		{Sources: []string{"polestar"}, Start: Bounds{After: h(17, 0), Before: h(17, 10)}, End: Bounds{After: h(17, 30), Before: h(17, 40)}},
	}
	completing := []CompletingTrip{
		// The car stopped five minutes at 08:20, between two readings: one trip for Runsten.
		{Source: "aaos_logging", SourceID: "b", Start: h(8, 25), End: h(8, 43)},
		{Source: "aaos_logging", SourceID: "a", Start: h(8, 4), End: h(8, 20), Track: true},
		{Source: "aximote", SourceID: "x", Start: h(8, 4), End: h(8, 43)},
		{Source: "aaos_logging", SourceID: "c", Start: h(12, 5), End: h(12, 33)},
		// Nothing Runsten read: left aside.
		{Source: "aaos_logging", SourceID: "d", Start: h(20, 0), End: h(20, 15), Track: true},
	}
	CompleteTrips(trips, completing)

	want := []Value[Completion]{
		{V: Completion{Sources: []string{"aaos_logging", "aximote"}, Start: h(8, 4), End: h(8, 43), Track: true}, OK: true},
		{V: Completion{Sources: []string{"aaos_logging"}, Start: h(12, 5), End: h(12, 33)}, OK: true},
		{},
	}
	for i, w := range want {
		if !reflect.DeepEqual(trips[i].Completion, w) {
			t.Errorf("trip %d: Completion = %+v, want %+v", i, trips[i].Completion, w)
		}
	}
	// The same drive recorded by two apps: one's tracks only, never both end to end.
	completing[0].Track = true
	completing[2].Track = true
	got := TrackOf(trips[0], completing)
	var ids []string
	for _, c := range got {
		ids = append(ids, c.SourceID)
	}
	if want := []string{"a", "b"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("TrackOf = %v, want %v", ids, want)
	}
	if got := TrackOf(trips[1], completing); len(got) != 0 {
		t.Errorf("TrackOf a trip completed without a track = %v", got)
	}
}

// The levels the car measured: the first drive's start, the last one's end, their energy
// on the derived trip's capacity. The API uploaded none around the drive, and the derived
// trip read the arrival's level at both ends.
func TestCompleteTripsLevels(t *testing.T) {
	h := func(hour, minute int) time.Time { return time.Date(2026, 12, 11, hour, minute, 0, 0, time.UTC) }
	soc := func(v float64) Value[float64] { return Value[float64]{V: v, OK: true} }
	capacity := Value[Capacity]{V: Capacity{KWh: 79, Source: CapacityCatalogNet}, OK: true}
	trip := Trip{
		Sources: []string{"polestar"}, Start: Bounds{After: h(10, 29), Before: h(11, 30)}, End: Bounds{After: h(11, 30), Before: h(12, 30)},
		StartSoC: soc(74), EndSoC: soc(74), Capacity: capacity,
	}
	for _, tt := range []struct {
		name       string
		completing []CompletingTrip
		want       Completion
	}{
		{
			name:       "one drive",
			completing: []CompletingTrip{{Source: "aaos_logging", Start: h(10, 54), End: h(11, 29), StartSoC: soc(80), EndSoC: soc(74)}},
			want: Completion{
				Sources: []string{"aaos_logging"}, Start: h(10, 54), End: h(11, 29),
				StartSoC: soc(80), EndSoC: soc(74), EnergyKWh: Value[float64]{V: 6.0 / 100 * 79, OK: true},
			},
		},
		{
			name: "a short stop",
			completing: []CompletingTrip{
				{Source: "aaos_logging", SourceID: "b", Start: h(11, 10), End: h(11, 29), StartSoC: soc(77), EndSoC: soc(74)},
				{Source: "aaos_logging", SourceID: "a", Start: h(10, 54), End: h(11, 5), StartSoC: soc(80), EndSoC: soc(78)},
			},
			want: Completion{
				Sources: []string{"aaos_logging"}, Start: h(10, 54), End: h(11, 29),
				StartSoC: soc(80), EndSoC: soc(74), EnergyKWh: Value[float64]{V: 6.0 / 100 * 79, OK: true},
			},
		},
		{
			// Of two apps recording the same drive, the one that has the level.
			name: "two sources, one without levels",
			completing: []CompletingTrip{
				{Source: "aximote", Start: h(10, 54), End: h(11, 29)},
				{Source: "aaos_logging", Start: h(10, 54), End: h(11, 29), StartSoC: soc(80), EndSoC: soc(74)},
			},
			want: Completion{
				Sources: []string{"aaos_logging", "aximote"}, Start: h(10, 54), End: h(11, 29),
				StartSoC: soc(80), EndSoC: soc(74), EnergyKWh: Value[float64]{V: 6.0 / 100 * 79, OK: true},
			},
		},
		{
			// Their clocks a minute apart: the level of the one that has it all the same.
			name: "two sources a minute apart, the first without levels",
			completing: []CompletingTrip{
				{Source: "aximote", Start: h(10, 54), End: h(11, 29)},
				{Source: "aaos_logging", Start: h(10, 55), End: h(11, 28), StartSoC: soc(80), EndSoC: soc(74), StartRangeKm: soc(320), EndRangeKm: soc(296)},
			},
			want: Completion{
				Sources: []string{"aaos_logging", "aximote"}, Start: h(10, 54), End: h(11, 29),
				StartSoC: soc(80), EndSoC: soc(74), StartRangeKm: soc(320), EndRangeKm: soc(296),
				EnergyKWh: Value[float64]{V: 6.0 / 100 * 79, OK: true},
			},
		},
		{
			name:       "without levels",
			completing: []CompletingTrip{{Source: "aximote", Start: h(10, 54), End: h(11, 29)}},
			want:       Completion{Sources: []string{"aximote"}, Start: h(10, 54), End: h(11, 29)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			trips := []Trip{trip}
			CompleteTrips(trips, tt.completing)
			if want := (Value[Completion]{V: tt.want, OK: true}); !reflect.DeepEqual(trips[0].Completion, want) {
				t.Errorf("Completion = %+v, want %+v", trips[0].Completion, want)
			}
			if trips[0].StartSoC != trip.StartSoC || trips[0].EnergyKWh != trip.EnergyKWh {
				t.Errorf("the trip's own levels changed: %+v", trips[0])
			}
		})
	}
}

// A reconstructed trip: Runsten never saw it driving, only its odometer. One drive of
// each source completes it; one source's several, an outage's, none.
func TestCompleteReconstructedTrip(t *testing.T) {
	h := func(hour, minute int) time.Time { return time.Date(2026, 12, 11, hour, minute, 0, 0, time.UTC) }
	soc := func(v float64) Value[float64] { return Value[float64]{V: v, OK: true} }
	// The odometer the car recorded at 11:30, then the next one, read at 14:30: 15 km.
	reconstructed := Trip{
		Reconstructed: true, Start: Bounds{After: h(11, 30), Before: h(14, 30)}, End: Bounds{After: h(11, 30), Before: h(14, 30)},
		DistanceKm: soc(15),
	}
	drive := CompletingTrip{Source: "aaos_logging", SourceID: "a", Start: h(13, 0), End: h(13, 33), DistanceKm: soc(15), StartSoC: soc(73), EndSoC: soc(72), Track: true}
	withDistance := func(c CompletingTrip, km float64) CompletingTrip { c.DistanceKm = soc(km); return c }
	for _, tt := range []struct {
		name       string
		trip       func(Trip) Trip
		completing []CompletingTrip
		want       Value[Completion]
		track      []string
	}{
		{
			name:       "one drive",
			completing: []CompletingTrip{drive},
			want:       Value[Completion]{V: Completion{Sources: []string{"aaos_logging"}, Start: h(13, 0), End: h(13, 33), Track: true, StartSoC: soc(73), EndSoC: soc(72)}, OK: true},
			track:      []string{"a"},
		},
		{
			name:       "the same drive recorded by two apps",
			completing: []CompletingTrip{drive, {Source: "aximote", SourceID: "x", Start: h(13, 1), End: h(13, 33), DistanceKm: soc(15.2)}},
			want:       Value[Completion]{V: Completion{Sources: []string{"aaos_logging", "aximote"}, Start: h(13, 0), End: h(13, 33), Track: true, StartSoC: soc(73), EndSoC: soc(72)}, OK: true},
			track:      []string{"a"},
		},
		{
			name:       "two drives",
			completing: []CompletingTrip{drive, {Source: "aaos_logging", SourceID: "b", Start: h(12, 0), End: h(12, 20), Track: true}},
		},
		{
			// Each app recorded another drive: two, not one recorded twice.
			name:       "two drives of two apps",
			completing: []CompletingTrip{drive, {Source: "aximote", SourceID: "y", Start: h(12, 0), End: h(12, 20), Track: true}},
		},
		{
			// The odometer's 15 km against the app's 14.
			name:       "a distance close to the odometer's",
			completing: []CompletingTrip{withDistance(drive, 14)},
			want:       Value[Completion]{V: Completion{Sources: []string{"aaos_logging"}, Start: h(13, 0), End: h(13, 33), Track: true, StartSoC: soc(73), EndSoC: soc(72)}, OK: true},
			track:      []string{"a"},
		},
		{
			// Nothing tells that its distance is the odometer's.
			name:       "a drive without a distance",
			completing: []CompletingTrip{func() CompletingTrip { c := drive; c.DistanceKm = Value[float64]{}; return c }()},
		},
		{
			// An outage's 120 km of which the app recorded a drive of 15.
			name:       "one drive of several",
			trip:       func(t Trip) Trip { t.DistanceKm = soc(120); return t },
			completing: []CompletingTrip{withDistance(drive, 15)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			trip := reconstructed
			if tt.trip != nil {
				trip = tt.trip(trip)
			}
			trips := []Trip{trip}
			CompleteTrips(trips, tt.completing)
			if !reflect.DeepEqual(trips[0].Completion, tt.want) {
				t.Errorf("Completion = %+v, want %+v", trips[0].Completion, tt.want)
			}
			var ids []string
			for _, c := range TrackOf(trip, tt.completing) {
				ids = append(ids, c.SourceID)
			}
			if !reflect.DeepEqual(ids, tt.track) {
				t.Errorf("TrackOf = %v, want %v", ids, tt.track)
			}
		})
	}
}

func TestSelectedTrackCoverage(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 11, 8, m, 0, 0, time.UTC) }
	tr := Trip{Start: Bounds{After: at(0)}, End: Bounds{Before: at(50)}}
	first := CompletingTrip{Source: "aaos_logging", SourceID: "a", Start: at(1), End: at(15), Track: true, Selected: true}
	last := CompletingTrip{Source: "aaos_logging", SourceID: "b", Start: at(35), End: at(49), Track: true, Selected: true}
	full := CompletingTrip{Source: "volvo_data_portal", SourceID: "v", Start: at(1), End: at(49), Track: true}
	for _, cs := range [][]CompletingTrip{{first, full}, {full, last, first}, {last, first, full}} {
		if got := TrackOf(tr, cs); !reflect.DeepEqual(got, []CompletingTrip{full}) {
			t.Errorf("full route lost: %+v", got)
		}
	}
	full.End = at(21)
	if got := TrackOf(tr, []CompletingTrip{last, full, first}); !reflect.DeepEqual(got, []CompletingTrip{first, last}) {
		t.Errorf("selected segments: %+v", got)
	}
}
