package core

import (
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
	// EnergyKWh is their change on the derived trip's capacity, as its own EnergyKWh.
	EnergyKWh Value[float64]
}

// CompletingTrip is a trip imported from another application that starts at or after
// the vehicle's first snapshot: kept to complete the derived trip it matches, never
// shown as a trip of its own.
type CompletingTrip struct {
	Source, SourceID string
	Start, End       time.Time // exact
	Track            bool
	StartSoC, EndSoC Value[float64]
}

// CompletionSlack is how far an imported trip may stand out of a derived trip's bounds
// and still complete it: the car's clock against the API's, and their roundings.
const CompletionSlack = 5 * time.Minute

// Completes reports whether c may complete t: t is a derived trip (not imported) whose
// bounds, from Start.After up to but not including End.Before, hold c's middle, and hold
// c within CompletionSlack. Derived trips never overlap, but two may share a reading,
// the end of one and the start of the next: the bounds are half-open so that an imported
// trip completes one of them at most. A reconstructed trip is completed only by a single
// drive of each source (completingOf): its bounds may hold several, an outage's.
func Completes(t Trip, c CompletingTrip) bool {
	if t.Import.OK || c.End.Before(c.Start) {
		return false
	}
	mid := c.Start.Add(c.End.Sub(c.Start) / 2)
	return !mid.Before(t.Start.After) && mid.Before(t.End.Before) &&
		!c.Start.Before(t.Start.After.Add(-CompletionSlack)) && !c.End.After(t.End.Before.Add(CompletionSlack))
}

// completingOf returns the trips of cs that complete t, in cs's order. A reconstructed
// trip that one source recorded as several drives is completed by none: Runsten never
// saw it driving, and nothing tells that the odometer's distance is theirs, nor which
// levels are its ends. Two sources recording the same drive still complete it.
func completingOf(t Trip, cs []CompletingTrip) []CompletingTrip {
	var out []CompletingTrip
	for _, c := range cs {
		if !Completes(t, c) {
			continue
		}
		if t.Reconstructed && slices.ContainsFunc(out, func(o CompletingTrip) bool { return o.Source == c.Source }) {
			return nil
		}
		out = append(out, c)
	}
	return out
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
		// The first to start gives the start level, the last to end the end level; of
		// two sources recording the same instant, the one that has it.
		if i == 0 || it.Start.Before(c.Start) || (it.Start.Equal(c.Start) && !c.StartSoC.OK) {
			c.Start, c.StartSoC = it.Start.UTC(), it.StartSoC
		}
		if i == 0 || it.End.After(c.End) || (it.End.Equal(c.End) && !c.EndSoC.OK) {
			c.End, c.EndSoC = it.End.UTC(), it.EndSoC
		}
		if !slices.Contains(c.Sources, it.Source) {
			c.Sources = append(c.Sources, it.Source)
		}
		c.Track = c.Track || it.Track
	}
	slices.Sort(c.Sources)
	c.EnergyKWh = energy(c.StartSoC, c.EndSoC, t.Capacity)
	return c, true
}

// TrackOf returns the completing trips whose tracks, end to end in the order they
// started, are t's: those of one source, the first in order that gives a track. Two
// sources may record the same drive: their tracks joined would draw it twice.
func TrackOf(t Trip, completing []CompletingTrip) []CompletingTrip {
	completing = completingOf(t, completing)
	source := ""
	for _, c := range completing {
		if c.Track && (source == "" || c.Source < source) {
			source = c.Source
		}
	}
	var out []CompletingTrip
	for _, c := range completing {
		if c.Track && c.Source == source {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b CompletingTrip) int { return a.Start.Compare(b.Start) })
	return out
}
