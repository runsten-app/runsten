package core

import (
	"slices"
	"sort"
	"time"
)

// ClimateSpans returns the stretches of time the records saw the climate running, oldest
// first: the cabin's (Climate.On) or a preconditioning. The battery heater alone is not
// counted: heating the battery in the cold is part of the standby. A value dated by the
// vehicle is the instant it was measured: a maker that repeats its latest value (Renault,
// Škoda) would otherwise stretch a climate seen once over every later read. An undated one
// spans its response, from its fetch to its latest confirmation. Each span is cut where the
// previous ends, so that they follow each other.
func ClimateSpans(records []Record) []Interval {
	var out []Interval
	for _, r := range records {
		c := r.Snapshot.Climate
		if r.Snapshot.Covers&FieldClimate == 0 || !c.OK {
			continue
		}
		var at time.Time
		switch {
		case on(c.V.On):
			at = c.V.On.At
		case on(c.V.Preconditioning):
			at = c.V.Preconditioning.At
		default:
			continue
		}
		if at.IsZero() {
			out = append(out, Interval{From: r.FetchedAt, To: r.CheckedAt})
		} else {
			out = append(out, Interval{From: at, To: at})
		}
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

// ClimateWindows returns, oldest first, the parts of the parked intervals whose next event
// is dated in [from, to) (Dated, as Summarize counts them) where a climate seen running leaves them out of the rate
// (climateWindow): the readings the statistics check. trips and charges are given as to
// Summarize.
func ClimateWindows(trips []Trip, charges []Charge, from, to time.Time, p Params) []Interval {
	evs := eventsOf(trips, charges)
	var out []Interval
	for i := 1; i < len(evs); i++ {
		start, end := evs[i-1].end.Before, evs[i].start.After
		if w, ok := climateWindow(start, end, p); ok && in(Dated(evs[i].start), from, to) {
			out = append(out, w)
		}
	}
	return out
}

// climateWindow is the part of the parked interval [from, to] where a climate seen running
// leaves it out of the rate: none under Params.MinParkedStop, which counts in no rate
// anyway, nor within Params.ParkedClimateMargin of its ends.
func climateWindow(from, to time.Time, p Params) (Interval, bool) {
	w := Interval{From: from.Add(p.ParkedClimateMargin), To: to.Add(-p.ParkedClimateMargin)}
	return w, to.Sub(from) >= p.MinParkedStop && w.From.Before(w.To)
}

// climateWithin tells whether one of the spans, as ClimateSpans returns them, lies partly
// within the open interval (w.From, w.To).
func climateWithin(spans []Interval, w Interval) bool {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].To.After(w.From) })
	return i < len(spans) && spans[i].From.Before(w.To)
}
