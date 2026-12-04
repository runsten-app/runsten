package core

import (
	"slices"
	"sort"
	"time"
)

// ClimateSpans returns the stretches of time the records saw the climate running, oldest
// first: the cabin's (Climate.On) or a preconditioning, each from a response's fetch to its
// latest confirmation. The battery heater alone is not counted: heating the battery in the
// cold is part of the standby. Each span is cut where the previous ends, so that they
// follow each other.
func ClimateSpans(records []Record) []Interval {
	var out []Interval
	for _, r := range records {
		c := r.Snapshot.Climate
		if r.Snapshot.Covers&FieldClimate == 0 || !c.OK || !on(c.V.On) && !on(c.V.Preconditioning) {
			continue
		}
		out = append(out, Interval{From: r.FetchedAt, To: r.CheckedAt})
	}
	slices.SortStableFunc(out, func(a, b Interval) int { return a.From.Compare(b.From) })
	kept := out[:0]
	var end time.Time
	for _, s := range out {
		s.From = later(s.From, end)
		if s.To.Before(s.From) {
			continue
		}
		kept = append(kept, s)
		end = s.To
	}
	return kept
}

func on(v Value[bool]) bool { return v.OK && v.V }

// LongStops returns the parked intervals of at least Params.MinParkedStop whose next event
// starts in [from, to), oldest first: those whose climate the statistics check. trips and
// charges are given as to Summarize.
func LongStops(trips []Trip, charges []Charge, from, to time.Time, p Params) []Interval {
	evs := eventsOf(trips, charges)
	var out []Interval
	for i := 1; i < len(evs); i++ {
		start, end := evs[i-1].end.Before, evs[i].start.After
		if in(end, from, to) && end.Sub(start) >= p.MinParkedStop {
			out = append(out, Interval{From: start, To: end})
		}
	}
	return out
}

// climateWithin tells whether one of the spans, as ClimateSpans returns them, lies partly
// within the open interval (from, to).
func climateWithin(spans []Interval, from, to time.Time) bool {
	if !from.Before(to) {
		return false
	}
	i := sort.Search(len(spans), func(i int) bool { return spans[i].To.After(from) })
	return i < len(spans) && spans[i].From.Before(to)
}
