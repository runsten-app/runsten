package core

import (
	"math"
	"slices"
	"time"
)

// Completion is what the imported trips completing a derived one tell of it (ADR 0057):
// the exact times, the track and the levels an application in the car recorded. The
// derived trip keeps its bounds, distance, state of charge and energy, Runsten's own
// readings: those the statistics count, consistent with the charges.
type Completion struct {
	Sources []string // the applications they were imported from, sorted
	// Start is the first one's start, End the last one's end, exact.
	Start, End time.Time
	Track      bool // one of them has a track
	// StartSoC is the first one's level at its start, EndSoC the last one's at its end,
	// as the car measured them: an API may upload none around a drive (the Polestar Data
	// Portal), and the derived trip then reads the arrival's level at both ends.
	StartSoC, EndSoC Value[float64]
	// StartRangeKm and EndRangeKm are the range the car displayed with them.
	StartRangeKm, EndRangeKm Value[float64]
	// EnergyKWh is their change on the derived trip's capacity, as its own EnergyKWh.
	EnergyKWh Value[float64]
}

// CompletingTrip is a trip imported from another application that starts at or after
// the vehicle's first snapshot: kept to complete the derived trip it matches, never
// shown as a trip of its own.
type CompletingTrip struct {
	Selected         bool // from selected archives, which may omit other drives
	Source, SourceID string
	Start, End       time.Time // exact
	Track            bool
	DistanceKm       Value[float64]
	StartSoC, EndSoC Value[float64]
	StartRangeKm     Value[float64]
	EndRangeKm       Value[float64]
}

// CompletionSlack is how far an imported trip may stand out of a derived trip's bounds
// and still complete it: the car's clock against the API's, and their roundings.
const CompletionSlack = 5 * time.Minute

// Completes reports whether c may complete t: t is a derived trip (not imported) whose
// bounds, from Start.After up to but not including End.Before, hold c's middle, and hold
// c within CompletionSlack. Derived trips never overlap, but two may share a reading,
// the end of one and the start of the next: the bounds are half-open so that an imported
// trip completes one of them at most. A reconstructed trip is completed only by a single
// drive (completingOf): its bounds may hold several, an outage's.
func Completes(t Trip, c CompletingTrip) bool {
	if t.Import.OK || c.End.Before(c.Start) {
		return false
	}
	mid := c.Start.Add(c.End.Sub(c.Start) / 2)
	return !mid.Before(t.Start.After) && mid.Before(t.End.Before) &&
		!c.Start.Before(t.Start.After.Add(-CompletionSlack)) && !c.End.After(t.End.Before.Add(CompletionSlack))
}

// completingOf returns the trips of cs that complete t, in cs's order. A reconstructed
// trip, which Runsten never saw driving, is completed only by one drive: a single trip
// of each source, all of them overlapping (two apps recording it), each with a distance
// close to the odometer's (when the trip has one). Its bounds may hold several drives, an
// outage's, of which the apps recorded one: nothing then tells its times nor its levels.
func completingOf(t Trip, cs []CompletingTrip) []CompletingTrip {
	var out []CompletingTrip
	for _, c := range cs {
		if Completes(t, c) {
			out = append(out, c)
		}
	}
	if !t.Reconstructed {
		return out
	}
	for i, c := range out {
		if !c.DistanceKm.OK || !closeDistance(c.DistanceKm, t.DistanceKm) {
			return nil
		}
		for _, o := range out[:i] {
			if o.Source == c.Source || !c.Start.Before(o.End) || !o.Start.Before(c.End) {
				return nil
			}
		}
	}
	// A selection can reveal a second drive and rule out a match above.
	// By itself it cannot establish that the outage held only one drive.
	return slices.DeleteFunc(out, func(c CompletingTrip) bool { return c.Selected })
}

// closeDistance reports whether an app's distance may be the odometer's: within 20 %, or
// 2 km for a short drive (the app's measure against the odometer). Either unknown tells
// nothing against it.
func closeDistance(app, odometer Value[float64]) bool {
	if !app.OK || !odometer.OK {
		return true
	}
	return math.Abs(app.V-odometer.V) <= max(2, 0.2*odometer.V)
}

// CompleteTrips sets the Completion of each trip that the completing trips complete:
// several when the car stopped briefly between two readings, which saw one trip. The
// others are left as they are. Only the completing trips that start within a trip's
// bounds, give or take CompletionSlack, are tried against it.
func CompleteTrips(trips []Trip, completing []CompletingTrip) {
	byStart := slices.Clone(completing)
	slices.SortStableFunc(byStart, func(a, b CompletingTrip) int { return a.Start.Compare(b.Start) })
	for i := range trips {
		t := &trips[i]
		from := t.Start.After.Add(-CompletionSlack)
		to := t.End.Before.Add(CompletionSlack)
		first, _ := slices.BinarySearchFunc(byStart, from, func(c CompletingTrip, at time.Time) int {
			return c.Start.Compare(at)
		})
		last := first
		for last < len(byStart) && !byStart[last].Start.After(to) {
			last++
		}
		if c, ok := completionOf(*t, byStart[first:last]); ok {
			t.Completion = Value[Completion]{V: c, OK: true}
		}
	}
}

// completionOf is what the trips of cs (by start) completing t tell of it.
func completionOf(t Trip, cs []CompletingTrip) (Completion, bool) {
	cs = completingOf(t, cs)
	if len(cs) == 0 {
		return Completion{}, false
	}
	var c Completion
	for i, it := range cs {
		if i == 0 || it.Start.Before(c.Start) {
			c.Start = it.Start.UTC()
		}
		if i == 0 || it.End.After(c.End) {
			c.End = it.End.UTC()
		}
		if !slices.Contains(c.Sources, it.Source) {
			c.Sources = append(c.Sources, it.Source)
		}
		c.Track = c.Track || it.Track
	}
	slices.Sort(c.Sources)
	// The start level is the first drive's, the end level the last one's: of two apps
	// recording it, their clocks a little apart, the first and the last that have one.
	var first, last *CompletingTrip
	for i := range cs {
		it := &cs[i]
		if it.StartSoC.OK && !it.Start.After(c.Start.Add(CompletionSlack)) && (first == nil || it.Start.Before(first.Start)) {
			first = it
		}
		if it.EndSoC.OK && !it.End.Before(c.End.Add(-CompletionSlack)) && (last == nil || it.End.After(last.End)) {
			last = it
		}
	}
	if first != nil {
		c.StartSoC, c.StartRangeKm = first.StartSoC, first.StartRangeKm
	}
	if last != nil {
		c.EndSoC, c.EndRangeKm = last.EndSoC, last.EndRangeKm
	}
	c.EnergyKWh = energy(c.StartSoC, c.EndSoC, t.Capacity)
	return c, true
}

// TrackOf joins tracks from one source in start order. When a selection may
// omit drives, prefer the source covering more of the trip. Otherwise keep
// source order, also used to break ties.
func TrackOf(t Trip, completing []CompletingTrip) []CompletingTrip {
	matches := completingOf(t, completing)
	slices.SortStableFunc(matches, func(a, b CompletingTrip) int { return a.Start.Compare(b.Start) })
	selected := slices.ContainsFunc(matches, func(c CompletingTrip) bool { return c.Selected && c.Track })
	type coverage struct {
		end      time.Time
		duration time.Duration
	}
	bySource := map[string]coverage{}
	source := ""
	for _, c := range matches {
		if !c.Track {
			continue
		}
		span := bySource[c.Source]
		if selected {
			// Count overlapping intervals once and leave gaps between drives out.
			start, end := c.Start, c.End
			if start.Before(t.Start.After) {
				start = t.Start.After
			}
			if end.After(t.End.Before) {
				end = t.End.Before
			}
			if start.Before(span.end) {
				start = span.end
			}
			if end.After(start) {
				span.duration += end.Sub(start)
				span.end = end
			}
		}
		bySource[c.Source] = span
		best := bySource[source].duration
		if source == "" || span.duration > best || (span.duration == best && c.Source < source) {
			source = c.Source
		}
	}
	return slices.DeleteFunc(matches, func(c CompletingTrip) bool { return !c.Track || c.Source != source })
}
