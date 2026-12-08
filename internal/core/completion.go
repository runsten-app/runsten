package core

import (
	"slices"
	"time"
)

// Completion is what the imported trips completing a derived one tell of it (ADR 0057):
// the exact times and the track an application in the car recorded. The derived trip
// keeps its bounds, distance, state of charge and energy, Runsten's own readings.
type Completion struct {
	Sources []string // the applications they were imported from, sorted
	// Start is the first one's start, End the last one's end, exact.
	Start, End time.Time
	Track      bool // one of them has a track
}

// CompletingTrip is a trip imported from another application that starts at or after
// the vehicle's first snapshot: kept to complete the derived trip it matches, never
// shown as a trip of its own.
type CompletingTrip struct {
	Source, SourceID string
	Start, End       time.Time // exact
	Track            bool
}

// CompletionSlack is how far an imported trip may stand out of a derived trip's bounds
// and still complete it: the car's clock against the API's, and their roundings.
const CompletionSlack = 5 * time.Minute

// Completes reports whether c completes t: t is an observed trip (neither reconstructed,
// its bounds too wide to tell, nor imported) whose bounds, from Start.After up to but
// not including End.Before, hold c's middle, and hold c within CompletionSlack. Derived
// trips never overlap, but two may share a reading, the end of one and the start of the
// next: the bounds are half-open so that an imported trip completes one of them at most.
func Completes(t Trip, c CompletingTrip) bool {
	if t.Reconstructed || t.Import.OK || c.End.Before(c.Start) {
		return false
	}
	mid := c.Start.Add(c.End.Sub(c.Start) / 2)
	return !mid.Before(t.Start.After) && mid.Before(t.End.Before) &&
		!c.Start.Before(t.Start.After.Add(-CompletionSlack)) && !c.End.After(t.End.Before.Add(CompletionSlack))
}

// CompleteTrips sets the Completion of each trip that the completing trips complete:
// several when the car stopped briefly between two readings, which saw one trip. The
// others are left as they are. Only the completing trips that start within a trip's
// bounds, give or take CompletionSlack, are tried against it.
func CompleteTrips(trips []Trip, completing []CompletingTrip) {
	byStart := slices.Clone(completing)
	slices.SortFunc(byStart, func(a, b CompletingTrip) int { return a.Start.Compare(b.Start) })
	for i := range trips {
		var c Completion
		found := false
		from := trips[i].Start.After.Add(-CompletionSlack)
		to := trips[i].End.Before.Add(CompletionSlack)
		first, _ := slices.BinarySearchFunc(byStart, from, func(c CompletingTrip, at time.Time) int {
			return c.Start.Compare(at)
		})
		for _, it := range byStart[first:] {
			if it.Start.After(to) {
				break
			}
			if !Completes(trips[i], it) {
				continue
			}
			if !found || it.Start.Before(c.Start) {
				c.Start = it.Start.UTC()
			}
			if !found || it.End.After(c.End) {
				c.End = it.End.UTC()
			}
			if !slices.Contains(c.Sources, it.Source) {
				c.Sources = append(c.Sources, it.Source)
			}
			c.Track = c.Track || it.Track
			found = true
		}
		if found {
			slices.Sort(c.Sources)
			trips[i].Completion = Value[Completion]{V: c, OK: true}
		}
	}
}

// TrackOf returns the completing trips whose tracks, end to end in the order they
// started, are t's: those of one source, the first in order that gives a track. Two
// sources may record the same drive: their tracks joined would draw it twice.
func TrackOf(t Trip, completing []CompletingTrip) []CompletingTrip {
	source := ""
	for _, c := range completing {
		if c.Track && Completes(t, c) && (source == "" || c.Source < source) {
			source = c.Source
		}
	}
	var out []CompletingTrip
	for _, c := range completing {
		if c.Track && c.Source == source && Completes(t, c) {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b CompletingTrip) int { return a.Start.Compare(b.Start) })
	return out
}
