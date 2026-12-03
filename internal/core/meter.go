package core

import "time"

// MeterReading is the index of a place's meter at a time, as the user read it: most
// often a MID-certified meter's, the home charger's or a dedicated one, which an employer
// refunding the charging at home may require.
type MeterReading struct {
	ID       string
	At       time.Time
	IndexKWh float64
}

// MeterTolerance is how far from a period's bound a reading may be taken and still stand
// for it: a meter is read by hand, on the first days of a month rather than at midnight.
const MeterTolerance = 7 * 24 * time.Hour

// MeterSpan returns the readings that stand for the bounds of the period [from, to): the
// reading closest to from, and the one closest to to, each within MeterTolerance of its
// bound, the first taken before the second. readings are in any order. ok is false
// without two such readings: the meter says nothing of the period.
func MeterSpan(readings []MeterReading, from, to time.Time) (start, end MeterReading, ok bool) {
	start, okStart := closestReading(readings, from)
	end, okEnd := closestReading(readings, to)
	if !okStart || !okEnd || !start.At.Before(end.At) {
		return MeterReading{}, MeterReading{}, false
	}
	return start, end, true
}

// closestReading returns the reading closest to t within MeterTolerance; between two as
// close, the earlier.
func closestReading(readings []MeterReading, t time.Time) (MeterReading, bool) {
	var best MeterReading
	var bestGap time.Duration
	found := false
	for _, r := range readings {
		gap := r.At.Sub(t).Abs()
		if gap > MeterTolerance {
			continue
		}
		if !found || gap < bestGap || (gap == bestGap && r.At.Before(best.At)) {
			best, bestGap, found = r, gap, true
		}
	}
	return best, found
}
