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
		{name: "a reconstructed trip", trip: Trip{Reconstructed: true, Start: derived.Start, End: derived.End}, c: imported("08:04", "08:44")},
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
