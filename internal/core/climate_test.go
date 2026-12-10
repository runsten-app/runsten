package core

import (
	"reflect"
	"testing"
	"time"
)

// A response tells the climate running by the cabin's climate or a preconditioning; the
// battery heater alone, the climate off or unknown, or a response that does not cover it,
// tell nothing.
func TestClimateSpans(t *testing.T) {
	rec := func(from, to string, c Value[Climate]) Record {
		return Record{FetchedAt: pt(from), CheckedAt: pt(to), Snapshot: Snapshot{Covers: FieldClimate, Climate: c}}
	}
	cl := func(c Climate) Value[Climate] { return Some(c, time.Time{}) }
	yes, no := Some(true, time.Time{}), Some(false, time.Time{})
	uncovered := rec("2026-06-01 01:00", "2026-06-01 01:30", cl(Climate{On: yes}))
	uncovered.Snapshot.Covers = FieldSleep
	got := ClimateSpans([]Record{
		rec("2026-06-01 05:00", "2026-06-01 05:00", cl(Climate{Preconditioning: yes})),
		rec("2026-06-01 02:00", "2026-06-01 03:00", cl(Climate{On: yes})),
		rec("2026-06-01 02:30", "2026-06-01 03:30", cl(Climate{On: yes})), // cut at 03:00
		rec("2026-06-01 04:00", "2026-06-01 04:10", cl(Climate{On: no, BatteryHeater: yes})),
		rec("2026-06-01 04:20", "2026-06-01 04:30", cl(Climate{})),
		rec("2026-06-01 04:40", "2026-06-01 04:50", Value[Climate]{}),
		uncovered,
		// Dated by the vehicle: the instant it was measured, however long it is read again.
		rec("2026-06-01 06:00", "2026-06-01 12:00", cl(Climate{On: Some(true, pt("2026-06-01 05:55"))})),
	})
	want := []Interval{
		{From: pt("2026-06-01 02:00"), To: pt("2026-06-01 03:00")},
		{From: pt("2026-06-01 03:00"), To: pt("2026-06-01 03:30")},
		{From: pt("2026-06-01 05:00"), To: pt("2026-06-01 05:00")},
		{From: pt("2026-06-01 05:55"), To: pt("2026-06-01 05:55")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spans\n got %+v\nwant %+v", got, want)
	}
}

// A stop of at least MinParkedStop during which a reading saw the climate running, further
// than ParkedClimateMargin from its edges, leaves the rate and the power, as a short one:
// still in the totals. Near its edges (just after a drive, a preconditioning before the
// next) it stays in.
func TestSummarizeParkedClimate(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-04 00:00")
	cap75 := known(Capacity{KWh: 75, Source: CapacityCatalogNet})
	trip := func(start string, soc float64) Trip {
		tr := drive(pt(start), pt(start).Add(10*time.Minute), 1, 0.2, soc, soc)
		tr.Capacity = cap75
		return tr
	}
	// Three stops of 13 h: 06:15 → 19:15, 19:30 → 08:30, 08:45 → 21:45.
	trips := []Trip{
		trip("2026-06-01 06:00", 80), trip("2026-06-01 19:15", 72), trip("2026-06-02 08:30", 70),
		trip("2026-06-02 21:45", 68),
	}
	climate := []Interval{
		// Within the first stop: left out.
		{From: pt("2026-06-01 12:00"), To: pt("2026-06-01 12:00")},
		// 30 minutes after the second starts, and the last 50 minutes before it ends.
		{From: pt("2026-06-01 19:35"), To: pt("2026-06-01 19:45")},
		{From: pt("2026-06-02 07:40"), To: pt("2026-06-02 08:30")},
	}
	rated := 26 * time.Hour
	want := ParkedStats{
		Intervals: 3, Time: 39 * time.Hour, SoCLossPct: 12, ClimateLeftOut: 1,
		SoCLossPctPerDay: val(4.0 / rated.Hours() * 24), PowerW: val(4 * 75.0 / 100 * 1000 / rated.Hours()),
	}
	s, err := Summarize(trips, nil, Costs{}, nil, nil, climate, from, to, paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Totals.Parked; !reflect.DeepEqual(got, want) {
		t.Errorf("parked = %+v\nwant     %+v", got, want)
	}

	stops := ParkedStops(trips, nil, nil, climate, from, to, DefaultParams())
	var flags []bool
	for _, st := range stops {
		flags = append(flags, st.Climate, st.Rated)
	}
	if want := []bool{true, false, false, true, false, true}; !reflect.DeepEqual(flags, want) {
		t.Errorf("climate, rated = %v, want %v", flags, want)
	}
	// The readings checked: each stop but its first and last hour.
	if got := ClimateWindows(trips, nil, from, to, DefaultParams()); len(got) != 3 ||
		got[0] != (Interval{From: pt("2026-06-01 07:15"), To: pt("2026-06-01 18:15")}) {
		t.Errorf("windows = %+v", got)
	}
}

// The windows checked are those of the stops Summarize counts: a stop counts where the
// event that ends it is dated. The night before a trip first seen after midnight, out of
// reach until then, is the morning's.
func TestClimateWindowsDated(t *testing.T) {
	evening := drive(pt("2026-06-01 15:00"), pt("2026-06-01 15:30"), 10, 2, 80, 78)
	morning := Trip{
		DetectedAt: pt("2026-06-02 06:58"), Start: Bounds{pt("2026-06-01 23:49"), pt("2026-06-02 06:58")},
		End: within(pt("2026-06-02 07:20"), 1), DistanceKm: val(10), StartSoC: val(77), EndSoC: val(75),
	}
	trips := []Trip{evening, morning}
	day := func(d string) (time.Time, time.Time) {
		from := pt("2026-06-" + d + " 00:00")
		return from, from.AddDate(0, 0, 1)
	}
	from, to := day("02")
	if got := ClimateWindows(trips, nil, from, to, DefaultParams()); len(got) != 1 {
		t.Errorf("2 June: windows = %+v, want the night's", got)
	}
	from, to = day("01")
	if got := ClimateWindows(trips, nil, from, to, DefaultParams()); len(got) != 0 {
		t.Errorf("1 June: windows = %+v, want none", got)
	}
}
