package core

import (
	"testing"
	"time"
)

func TestMeterSpan(t *testing.T) {
	day := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 0, 0, 0, time.UTC) }
	from, to := day(time.November, 1, 0), day(time.December, 1, 0)
	r := func(id string, at time.Time, kwh float64) MeterReading {
		return MeterReading{ID: id, At: at, IndexKWh: kwh}
	}
	cases := []struct {
		name       string
		readings   []MeterReading
		start, end string // "" when there is no span
	}{
		{"none", nil, "", ""},
		{"read on the first days", []MeterReading{r("dec", day(time.December, 2, 9), 1300), r("nov", day(time.November, 1, 9), 1000)}, "nov", "dec"},
		{"the closest to each bound", []MeterReading{
			r("oct", day(time.October, 31, 20), 990), r("nov", day(time.November, 2, 9), 1010),
			r("mid", day(time.November, 15, 9), 1150), r("end", day(time.November, 30, 20), 1290),
		}, "oct", "end"},
		{"a tie goes to the earlier", []MeterReading{r("before", day(time.October, 31, 12), 1), r("after", day(time.November, 1, 12), 2), r("dec", day(time.December, 1, 0), 3)}, "before", "dec"},
		{"too far from the start", []MeterReading{r("mid", day(time.November, 15, 9), 1150), r("dec", day(time.December, 1, 9), 1300)}, "", ""},
		{"too far from the end", []MeterReading{r("nov", day(time.November, 1, 9), 1000), r("mid", day(time.November, 20, 9), 1150)}, "", ""},
		{"exactly the tolerance", []MeterReading{r("a", from.Add(-MeterTolerance), 1000), r("b", to.Add(MeterTolerance), 1300)}, "a", "b"},
		{"one reading for both bounds", []MeterReading{r("one", day(time.November, 4, 0), 1000)}, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, end, ok := MeterSpan(c.readings, from, to)
			if ok != (c.start != "") || start.ID != c.start || end.ID != c.end {
				t.Errorf("MeterSpan = %q, %q, %v; want %q, %q", start.ID, end.ID, ok, c.start, c.end)
			}
		})
	}
	// A week-long period: one reading cannot be its start and its end.
	short := []MeterReading{r("a", day(time.November, 1, 0), 1), r("b", day(time.November, 8, 0), 2)}
	if s, e, ok := MeterSpan(short, day(time.November, 1, 0), day(time.November, 8, 0)); !ok || s.ID != "a" || e.ID != "b" {
		t.Errorf("week: %q, %q, %v", s.ID, e.ID, ok)
	}
}
