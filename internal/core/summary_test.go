package core

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Europe/Paris whatever the host
)

var paris = mustLoad("Europe/Paris")

func mustLoad(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

// pt is a wall time in Paris, "2026-03-29 08:00".
func pt(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, paris)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

// utc is an RFC 3339 time.
func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// within returns the bounds [t, t+n min].
func within(t time.Time, n int) Bounds { return Bounds{t, t.Add(time.Duration(n) * time.Minute)} }

// drive is an observed trip starting within 5 minutes after start and ending within 5
// minutes after end, with a known distance, energy and SoC.
func drive(start, end time.Time, km, kwh, fromSoC, toSoC float64) Trip {
	return Trip{
		DetectedAt: start.Add(5 * time.Minute), Start: within(start, 5), End: within(end, 5),
		DistanceKm: val(km), EnergyKWh: val(kwh), StartSoC: val(fromSoC), EndSoC: val(toSoC),
	}
}

// plug is an observed charge, bounded like drive.
func plug(start, end time.Time, typ ChargeType, socKWh, powerKWh, fromSoC, toSoC float64) Charge {
	return Charge{
		DetectedAt: start.Add(5 * time.Minute), Start: within(start, 5), End: within(end, 5),
		Type: known(typ), EnergySoCKWh: val(socKWh), EnergyPowerKWh: val(powerKWh),
		StartSoC: val(fromSoC), EndSoC: val(toSoC),
	}
}

func unknown[T any]() Value[T] { return Value[T]{} }

func TestSummarizeIntervals(t *testing.T) {
	for _, tt := range []struct {
		name     string
		from, to time.Time
		loc      *time.Location
		bucket   Bucket
		want     [][2]string // limits, RFC 3339 in UTC
		wantErr  error
	}{
		{name: "totals only", from: pt("2026-03-01 00:00"), to: pt("2026-04-01 00:00"), loc: paris},
		{
			name: "day of 23 hours", from: pt("2026-03-29 00:00"), to: pt("2026-03-30 00:00"), loc: paris, bucket: BucketDay,
			want: [][2]string{{"2026-03-28T23:00:00Z", "2026-03-29T22:00:00Z"}},
		},
		{
			name: "day of 25 hours", from: pt("2026-10-25 00:00"), to: pt("2026-10-26 00:00"), loc: paris, bucket: BucketDay,
			want: [][2]string{{"2026-10-24T22:00:00Z", "2026-10-25T23:00:00Z"}},
		},
		{
			// From the start of the day holding from, to the end of the day holding the
			// instant before to.
			name: "partial days", from: pt("2026-06-01 10:00"), to: pt("2026-06-03 00:00"), loc: paris, bucket: BucketDay,
			want: [][2]string{
				{"2026-05-31T22:00:00Z", "2026-06-01T22:00:00Z"},
				{"2026-06-01T22:00:00Z", "2026-06-02T22:00:00Z"},
			},
		},
		{
			name: "one second into the next day", from: pt("2026-06-01 10:00"), to: pt("2026-06-03 00:00").Add(time.Second),
			loc: paris, bucket: BucketDay,
			want: [][2]string{
				{"2026-05-31T22:00:00Z", "2026-06-01T22:00:00Z"},
				{"2026-06-01T22:00:00Z", "2026-06-02T22:00:00Z"},
				{"2026-06-02T22:00:00Z", "2026-06-03T22:00:00Z"},
			},
		},
		{
			name: "weeks across both changes of time", from: pt("2026-03-29 12:00"), to: pt("2026-10-26 00:00"), loc: paris,
			bucket: BucketWeek,
			want: func() [][2]string {
				// Monday 23 March, winter time; 31 weeks up to Monday 26 October, winter
				// time again.
				var w [][2]string
				for i := range 31 {
					s := time.Date(2026, 3, 23+7*i, 0, 0, 0, 0, paris).UTC()
					e := time.Date(2026, 3, 30+7*i, 0, 0, 0, 0, paris).UTC()
					w = append(w, [2]string{s.Format(time.RFC3339), e.Format(time.RFC3339)})
				}
				return w
			}(),
		},
		{
			name: "week of 167 hours", from: pt("2026-03-29 00:00"), to: pt("2026-03-29 01:00"), loc: paris, bucket: BucketWeek,
			want: [][2]string{{"2026-03-22T23:00:00Z", "2026-03-29T22:00:00Z"}},
		},
		{
			name: "week of 169 hours", from: pt("2026-10-19 00:00"), to: pt("2026-10-20 00:00"), loc: paris, bucket: BucketWeek,
			want: [][2]string{{"2026-10-18T22:00:00Z", "2026-10-25T23:00:00Z"}},
		},
		{
			// 2026-12-31 is a Thursday: ISO week 53 of 2026 runs from Monday 28 December
			// to Sunday 3 January.
			name: "ISO weeks across a new year", from: pt("2027-01-01 00:00"), to: pt("2027-01-05 00:00"), loc: paris,
			bucket: BucketWeek,
			want: [][2]string{
				{"2026-12-27T23:00:00Z", "2027-01-03T23:00:00Z"},
				{"2027-01-03T23:00:00Z", "2027-01-10T23:00:00Z"},
			},
		},
		{
			name: "week from a Monday", from: pt("2026-06-01 00:00"), to: pt("2026-06-08 00:00"), loc: paris, bucket: BucketWeek,
			want: [][2]string{{"2026-05-31T22:00:00Z", "2026-06-07T22:00:00Z"}},
		},
		{
			name: "months of 31, 28, 31 less an hour, and 30 days", from: pt("2026-01-15 12:00"), to: pt("2026-04-30 00:00"),
			loc: paris, bucket: BucketMonth,
			want: [][2]string{
				{"2025-12-31T23:00:00Z", "2026-01-31T23:00:00Z"},
				{"2026-01-31T23:00:00Z", "2026-02-28T23:00:00Z"},
				{"2026-02-28T23:00:00Z", "2026-03-31T22:00:00Z"},
				{"2026-03-31T22:00:00Z", "2026-04-30T22:00:00Z"},
			},
		},
		{
			name: "month of 29 days", from: pt("2028-02-10 00:00"), to: pt("2028-03-01 00:00"), loc: paris, bucket: BucketMonth,
			want: [][2]string{{"2028-01-31T23:00:00Z", "2028-02-29T23:00:00Z"}},
		},
		{
			name: "UTC when no location", from: utc("2026-06-01T10:00:00Z"), to: utc("2026-06-01T11:00:00Z"), bucket: BucketDay,
			want: [][2]string{{"2026-06-01T00:00:00Z", "2026-06-02T00:00:00Z"}},
		},
		{
			name: "400 intervals", from: utc("2025-01-01T00:00:00Z"), to: utc("2025-01-01T00:00:00Z").AddDate(0, 0, 400),
			loc: time.UTC, bucket: BucketDay,
			want: func() [][2]string {
				var w [][2]string
				for i := range 400 {
					s := utc("2025-01-01T00:00:00Z").AddDate(0, 0, i)
					w = append(w, [2]string{s.Format(time.RFC3339), s.AddDate(0, 0, 1).Format(time.RFC3339)})
				}
				return w
			}(),
		},
		{
			name: "401 intervals", from: utc("2025-01-01T00:00:00Z"), to: utc("2025-01-01T00:00:01Z").AddDate(0, 0, 400),
			loc: time.UTC, bucket: BucketDay, wantErr: ErrTooManyBuckets,
		},
		{
			name: "too many intervals, however long", from: utc("2000-01-01T00:00:00Z"), to: utc("2100-01-01T00:00:00Z"),
			loc: time.UTC, bucket: BucketWeek, wantErr: ErrTooManyBuckets,
		},
		{
			name: "a century of totals", from: utc("2000-01-01T00:00:00Z"), to: utc("2100-01-01T00:00:00Z"), loc: time.UTC,
		},
		{name: "empty period", from: pt("2026-06-01 00:00"), to: pt("2026-06-01 00:00"), loc: paris, wantErr: ErrEmptyPeriod},
		{
			name: "reversed period", from: pt("2026-06-02 00:00"), to: pt("2026-06-01 00:00"), loc: paris, bucket: BucketDay,
			wantErr: ErrEmptyPeriod,
		},
		{
			name: "unknown bucket", from: pt("2026-06-01 00:00"), to: pt("2026-06-02 00:00"), loc: paris, bucket: "year",
			wantErr: ErrUnknownBucket,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Summarize(nil, nil, Costs{}, nil, nil, nil, tt.from, tt.to, tt.loc, tt.bucket, ChargesAt{}, DefaultParams())
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.bucket == BucketNone && s.Buckets != nil {
				t.Errorf("buckets = %v, want none", s.Buckets)
			}
			var got [][2]string
			for _, b := range s.Buckets {
				if b.Start.Location() != time.UTC || b.End.Location() != time.UTC {
					t.Errorf("bucket %v not in UTC", b)
				}
				if b.Stats != (Stats{}) {
					t.Errorf("bucket %s: stats = %+v, want zero", b.Start, b.Stats)
				}
				got = append(got, [2]string{b.Start.Format(time.RFC3339), b.End.Format(time.RFC3339)})
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buckets = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSummarizeAttachment(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-04 00:00")
	// Out of reach overnight (an underground car park): the last reading at rest the
	// evening before, the first seen driving in the morning.
	morning := Trip{
		DetectedAt: pt("2026-06-03 06:58"), Start: Bounds{pt("2026-06-02 23:49"), pt("2026-06-03 06:58")},
		End: within(pt("2026-06-03 06:59"), 1), DistanceKm: val(3), EnergyKWh: val(1), StartSoC: val(75), EndSoC: val(75),
	}
	trips := []Trip{
		drive(pt("2026-05-31 23:00"), pt("2026-05-31 23:30"), 10, 2, 80, 78), // before the period: parked only
		drive(pt("2026-06-01 23:50"), pt("2026-06-02 00:10"), 20, 3, 78, 75), // across midnight: 1 June
		morning, // seen driving on 3 June: 3 June, not 2 June
		drive(pt("2026-06-03 23:54"), pt("2026-06-04 00:20"), 5, 1, 75, 74), // seen at 23:59: 3 June
		drive(pt("2026-06-03 23:58"), pt("2026-06-04 00:30"), 7, 1, 74, 73), // not seen before 00:03: out
	}
	s, err := Summarize(trips, nil, Costs{}, nil, nil, nil, from, to, paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	// A parked interval counts where the event that ends it is dated: the night before
	// the morning's trip on 3 June.
	for i, want := range []struct{ count, parked int }{{1, 1}, {0, 0}, {2, 2}} {
		b := s.Buckets[i].Stats
		if b.Trips.Count != want.count || b.Parked.Intervals != want.parked {
			t.Errorf("day %d: %d trips and %d parked intervals, want %d and %d",
				i+1, b.Trips.Count, b.Parked.Intervals, want.count, want.parked)
		}
	}
	if s.Totals.Trips.Count != 3 || s.Totals.Trips.DistanceKm != 28 {
		t.Errorf("totals = %+v", s.Totals.Trips)
	}
}

// A charge is dated as a trip: by the first reading that saw it charging, and a
// reconstructed one by the reading that revealed it.
func TestSummarizeDatesCharges(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-04 00:00")
	charges := []Charge{
		{ // plugged in out of reach, seen charging after midnight
			DetectedAt: pt("2026-06-02 00:10"), Start: Bounds{pt("2026-06-01 23:30"), pt("2026-06-02 00:10")},
			End: within(pt("2026-06-02 02:00"), 5), StartSoC: val(40), EndSoC: val(60), EnergySoCKWh: val(15),
		},
		{ // never seen: the morning's reading revealed it
			DetectedAt: pt("2026-06-03 06:58"), Reconstructed: true,
			Start: Bounds{pt("2026-06-02 22:00"), pt("2026-06-03 06:58")}, End: Bounds{pt("2026-06-02 22:00"), pt("2026-06-03 06:58")},
			StartSoC: val(55), EndSoC: val(80), EnergySoCKWh: val(19),
		},
	}
	s, err := Summarize(nil, charges, Costs{}, nil, nil, nil, from, to, paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct{ count, reconstructed int }{{0, 0}, {1, 0}, {1, 1}} {
		b := s.Buckets[i].Charges
		if b.Count != want.count || b.Reconstructed != want.reconstructed {
			t.Errorf("day %d: %d charges, %d reconstructed, want %d and %d", i+1, b.Count, b.Reconstructed, want.count, want.reconstructed)
		}
	}
}

func TestSummarizeTrips(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	for _, tt := range []struct {
		name  string
		trips []Trip
		want  TripStats
	}{
		{name: "no trip: zero sums, unknown consumption"},
		{
			// Bounds [0, 5] and [30, 35] minutes: 25 to 35 minutes, as the front shows it.
			name:  "one trip",
			trips: []Trip{drive(t1, t1.Add(30*time.Minute), 12, 3, 80, 77)},
			want: TripStats{
				Count: 1, DistanceKm: 12, EnergyKWh: 3, DrivingTime: Span{25 * time.Minute, 35 * time.Minute},
				ConsumptionKWhPer100km: val(25),
			},
		},
		{
			// Overlapping bounds: the minimum is 0, never negative (honestDuration).
			name: "short trip with wide bounds",
			trips: []Trip{{
				DetectedAt: t1, Start: within(t1, 10), End: within(t1.Add(4*time.Minute), 8),
				DistanceKm: val(1), EnergyKWh: val(0.5),
			}},
			want: TripStats{
				Count: 1, DistanceKm: 1, EnergyKWh: 0.5, DrivingTime: Span{0, 12 * time.Minute},
				ConsumptionKWhPer100km: val(50),
			},
		},
		{
			name: "consumption over the complete trips only",
			trips: []Trip{
				drive(h(0), h(1), 10, 2, 80, 78),
				drive(h(2), h(3), 30, 4, 78, 73),
				func() Trip { // unknown energy
					tr := drive(h(4), h(5), 5, 0, 73, 0)
					tr.EnergyKWh, tr.EndSoC = unknown[float64](), unknown[float64]()
					return tr
				}(),
				func() Trip { // unknown distance
					tr := drive(h(6), h(7), 0, 3, 72, 68)
					tr.DistanceKm = unknown[float64]()
					return tr
				}(),
				drive(h(8), h(9), 0, 1, 68, 67), // no distance: no consumption
			},
			want: TripStats{
				Count: 5, DistanceKm: 45, DistanceUnknown: 1, EnergyKWh: 10, EnergyUnknown: 1,
				DrivingTime:            Span{5 * 55 * time.Minute, 5 * 65 * time.Minute},
				ConsumptionKWhPer100km: val(15), // 6 kWh over 40 km
			},
		},
		{
			name: "no complete trip",
			trips: []Trip{func() Trip {
				tr := drive(h(0), h(1), 10, 0, 80, 78)
				tr.EnergyKWh = unknown[float64]()
				return tr
			}()},
			want: TripStats{
				Count: 1, DistanceKm: 10, EnergyUnknown: 1, DrivingTime: Span{55 * time.Minute, 65 * time.Minute},
			},
		},
		{
			// A reconstructed trip has a distance and an energy, but no duration.
			name: "reconstructed trip",
			trips: []Trip{
				drive(h(0), h(1), 10, 2, 80, 78),
				{
					DetectedAt: h(9), Reconstructed: true, Start: Bounds{h(2), h(9)}, End: Bounds{h(2), h(9)},
					DistanceKm: val(30), EnergyKWh: val(6), StartSoC: val(78), EndSoC: val(71),
				},
			},
			want: TripStats{
				Count: 2, Reconstructed: 1, DistanceKm: 40, EnergyKWh: 8,
				DrivingTime: Span{55 * time.Minute, 65 * time.Minute}, DrivingTimeUnknown: 1,
				ConsumptionKWhPer100km: val(20),
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Summarize(tt.trips, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
			if err != nil {
				t.Fatal(err)
			}
			tt.want.Cost.Unknown = tt.want.Count // no trip cost given (TestSummarizeTripCosts)
			tt.want.Fuel.Unknown = tt.want.Count // nor a fuel (TestSummarizeFuel)
			if got := s.Totals.Trips; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("trips = %+v\nwant    %+v", got, tt.want)
			}
		})
	}
}

// The observed trips of the period spread over bands of distance, each with its
// consumption; a reconstructed trip, one without a distance, and one before the period
// are left out of every band.
func TestSummarizeTripsByDistance(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	noDistance := drive(h(6), h(7), 0, 1, 60, 59)
	noDistance.DistanceKm = unknown[float64]()
	trips := []Trip{
		drive(h(-24), h(-23), 3, 1, 90, 89), // the day before: it opens the parked time only
		drive(h(0), h(1), 4.9, 1, 89, 88),
		drive(h(1), h(2), 5, 1, 88, 87), // a limit belongs to the band above
		drive(h(2), h(3), 15, 3, 87, 83),
		drive(h(3), h(4), 140, 21, 83, 50),
		{
			DetectedAt: h(5), Reconstructed: true, Start: Bounds{h(4), h(5)}, End: Bounds{h(4), h(5)},
			DistanceKm: val(30), EnergyKWh: val(6), StartSoC: val(50), EndSoC: val(40),
		},
		noDistance,
	}
	s, err := Summarize(trips, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	want := TripsByDistance{
		Bands: []DistanceBand{
			{MinKm: 0, MaxKm: val(5), Count: 1, ConsumptionKWhPer100km: val(1 * 100 / 4.9)},
			{MinKm: 5, MaxKm: val(20), Count: 2, ConsumptionKWhPer100km: val(20)}, // 4 kWh over 20 km
			{MinKm: 20, MaxKm: val(50)},
			{MinKm: 50, MaxKm: val(100)},
			{MinKm: 100, Count: 1, ConsumptionKWhPer100km: val(15)},
		},
		LeftOut: 2,
	}
	if got := s.TripsByDistance; !reflect.DeepEqual(got, want) {
		t.Errorf("by distance = %+v\nwant          %+v", got, want)
	}
}

// The observed trips of the period with an outside temperature spread over bands of 5 °C,
// from the coldest holding one to the warmest, an empty one between them included; each
// band has its distance, consumption and speed by bounds. A reconstructed trip, one
// without a temperature, and one before the period are left out of every band.
func TestSummarizeTripsByTemperature(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	at := func(tr Trip, c float64) Trip {
		tr.OutsideTempC = val(c)
		return tr
	}
	noDistance := at(drive(h(6), h(7), 0, 1, 60, 59), 13)
	noDistance.DistanceKm = unknown[float64]()
	trips := []Trip{
		at(drive(h(-24), h(-23), 3, 1, 90, 89), -20), // the day before
		at(drive(h(0), h(1), 60, 12, 89, 70), -3.5),
		at(drive(h(1), h(2), 30, 3, 70, 66), 0), // a limit belongs to the band above
		at(drive(h(2), h(3), 30, 6, 66, 58), 4.9),
		at(drive(h(3), h(4), 120, 18, 58, 30), 12),
		drive(h(4), h(5), 10, 2, 30, 28), // a vehicle that tells no temperature
		{
			DetectedAt: h(6), Reconstructed: true, Start: Bounds{h(5), h(6)}, End: Bounds{h(5), h(6)},
			DistanceKm: val(30), EnergyKWh: val(6), StartSoC: val(28), EndSoC: val(20),
		},
		noDistance,
	}
	s, err := Summarize(trips, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	// Each trip lasts an hour, known within 5 minutes at both ends: 55 to 65 minutes.
	speed := func(km float64, trips int) Value[Rate] {
		low, high := time.Duration(trips)*65*time.Minute, time.Duration(trips)*55*time.Minute
		return known(Rate{Min: km / low.Hours(), Max: val(km / high.Hours())})
	}
	want := TripsByTemperature{
		Bands: []TemperatureBand{
			{MinC: -5, Count: 1, DistanceKm: 60, ConsumptionKWhPer100km: val(20), Speed: speed(60, 1)},
			{MinC: 0, Count: 2, DistanceKm: 60, ConsumptionKWhPer100km: val(15), Speed: speed(60, 2)},
			{MinC: 5},
			// The trip without a distance counts, out of the consumption and the speed.
			{MinC: 10, Count: 2, DistanceKm: 120, DistanceUnknown: 1, ConsumptionKWhPer100km: val(15), Speed: speed(120, 1)},
		},
		LeftOut: 2,
	}
	if got := s.TripsByTemperature; !reflect.DeepEqual(got, want) {
		t.Errorf("by temperature = %+v\nwant             %+v", got, want)
	}
}

// Without a trip that tells its temperature, there is no band; a speed whose bounds allow
// no time has no upper bound.
func TestSummarizeTripsByTemperatureEdges(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	s, err := Summarize([]Trip{drive(t1, t1.Add(time.Hour), 10, 2, 80, 78)}, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.TripsByTemperature, (TripsByTemperature{Bands: []TemperatureBand{}, LeftOut: 1}); !reflect.DeepEqual(got, want) {
		t.Errorf("without a temperature = %+v, want %+v", got, want)
	}

	// Seen parked, then parked elsewhere 10 minutes later: the trip lasted 0 to 10 minutes.
	short := Trip{
		DetectedAt: t1.Add(10 * time.Minute), Start: Bounds{t1, t1.Add(10 * time.Minute)}, End: Bounds{t1, t1.Add(10 * time.Minute)},
		DistanceKm: val(5), OutsideTempC: val(-0.5),
	}
	s, err = Summarize([]Trip{short}, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	want := []TemperatureBand{{MinC: -5, Count: 1, DistanceKm: 5, Speed: known(Rate{Min: 30})}}
	if got := s.TripsByTemperature.Bands; !reflect.DeepEqual(got, want) {
		t.Errorf("short trip = %+v, want %+v", got, want)
	}

	// The odometer unchanged over a trip: a known speed of 0, not an unknown one.
	still := drive(t1, t1.Add(time.Hour), 0, 0.2, 80, 80)
	still.OutsideTempC = val(3.0)
	s, err = Summarize([]Trip{still}, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.TripsByTemperature.Bands[0].Speed, known(Rate{Min: 0, Max: val(0.0)}); !reflect.DeepEqual(got, want) {
		t.Errorf("zero distance's speed = %+v, want %+v", got, want)
	}

	// A temperature out of [MinTemperatureC, MaxTemperatureC) is a wrong reading: left out,
	// never thousands of empty bands up to it; NaN too.
	trips := []Trip{drive(t1, t1.Add(time.Hour), 10, 2, 80, 78), drive(t1.Add(2*time.Hour), t1.Add(3*time.Hour), 10, 2, 78, 76), drive(t1.Add(4*time.Hour), t1.Add(5*time.Hour), 10, 2, 76, 74), drive(t1.Add(6*time.Hour), t1.Add(7*time.Hour), 10, 2, 74, 72)}
	trips[0].OutsideTempC = val(12.0)
	trips[1].OutsideTempC = val(1e6)
	trips[2].OutsideTempC = val(-60.5)
	trips[3].OutsideTempC = val(math.NaN())
	s, err = Summarize(trips, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.TripsByTemperature; len(got.Bands) != 1 || got.Bands[0].MinC != 10 || got.LeftOut != 3 {
		t.Errorf("out of range = %+v, want the 10 °C band alone and 3 left out", got)
	}
}

// A plug-in hybrid's summary has no consumption, in the totals, the intervals or the
// bands, and keeps every other figure; the summary it came from is left as it was.
func TestSummaryWithoutConsumption(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	trips := []Trip{drive(t1, t1.Add(time.Hour), 41, 1.3, 60, 55), drive(t1.Add(3*time.Hour), t1.Add(4*time.Hour), 12, 2, 55, 47)}
	trips[0].OutsideTempC = val(4.0)
	s, err := Summarize(trips, nil, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	h := s.WithoutConsumption()

	if h.Totals.Trips.ConsumptionKWhPer100km.OK {
		t.Errorf("totals' consumption = %v, want unknown", h.Totals.Trips.ConsumptionKWhPer100km)
	}
	for i, b := range h.Buckets {
		if b.Trips.ConsumptionKWhPer100km.OK {
			t.Errorf("bucket %d's consumption = %v, want unknown", i, b.Trips.ConsumptionKWhPer100km)
		}
	}
	for i, b := range h.TripsByDistance.Bands {
		if b.ConsumptionKWhPer100km.OK {
			t.Errorf("band %d's consumption = %v, want unknown", i, b.ConsumptionKWhPer100km)
		}
	}
	for i, b := range h.TripsByTemperature.Bands {
		if b.ConsumptionKWhPer100km.OK || !b.Speed.OK {
			t.Errorf("temperature band %d = %+v, want no consumption, its speed kept", i, b)
		}
	}
	if h.Totals.Trips.Count != 2 || h.Totals.Trips.DistanceKm != 53 || h.Totals.Trips.EnergyKWh != 3.3 {
		t.Errorf("trips = %+v, want the same counts, distance and energy", h.Totals.Trips)
	}
	if !s.Totals.Trips.ConsumptionKWhPer100km.OK || !s.Buckets[0].Trips.ConsumptionKWhPer100km.OK ||
		!s.TripsByDistance.Bands[1].ConsumptionKWhPer100km.OK || !s.TripsByTemperature.Bands[0].ConsumptionKWhPer100km.OK {
		t.Error("the original summary lost its consumption")
	}
}

// The observed charges of the period count by the SoC they started and ended at, rounded
// to the nearest point; a reconstructed charge and one without a SoC are left out.
func TestSummarizeChargesBySoC(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	noEnd := plug(h(4), h(5), AC, 0, 0, 30, 0)
	noEnd.EndSoC = unknown[float64]()
	charges := []Charge{
		plug(h(-24), h(-23), AC, 10, 10, 10, 90), // the day before
		plug(h(0), h(2), AC, 16, 15, 19.6, 80),
		plug(h(2), h(3), DC, 40, 38, 20, 100.2),
		plug(h(3), h(4), AC, 8, 8, 20.4, 80),
		{
			DetectedAt: h(9), Reconstructed: true, Start: Bounds{h(5), h(9)}, End: Bounds{h(5), h(9)},
			EnergySoCKWh: val(20), StartSoC: val(55), EndSoC: val(80),
		},
		noEnd,
	}
	s, err := Summarize(nil, charges, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	var want ChargesBySoC
	want.Start[20] = 3
	want.End[80], want.End[100] = 2, 1
	want.LeftOut = 2
	if got := s.ChargesBySoC; got != want {
		t.Errorf("by SoC = %+v\nwant     %+v", got, want)
	}
}

// The charges of the period group by the place their cost takes, then outside every
// place by type, then without a position; reconstructed ones are counted, and a place
// without a charge is left out.
func TestSummarizeChargesByPlace(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	home := Place{ID: "home", Name: "Home", Position: Position{Lat: 59.33, Lon: 18.06}, RadiusM: 100, WithoutPosition: true}
	work := Place{ID: "work", Name: "Work", Position: Position{Lat: 59.40, Lon: 17.95}, RadiusM: 100}
	empty := Place{ID: "empty", Name: "Cabin", Position: Position{Lat: 61, Lon: 14}, RadiusM: 100}
	away := Position{Lat: 55.6, Lon: 13}
	at := func(c Charge, p Value[Position]) Charge { c.Position = p; return c }
	noEnergy := at(plug(h(3), h(4), AC, 0, 0, 50, 60), known(work.Position))
	noEnergy.EnergySoCKWh = unknown[float64]()
	reconstructed := Charge{
		DetectedAt: h(9), Reconstructed: true, Start: Bounds{h(5), h(9)}, End: Bounds{h(5), h(9)},
		EnergySoCKWh: val(12), StartSoC: val(40), EndSoC: val(60),
	}
	lost := reconstructed // reconstructed outside every place: no type
	lost.DetectedAt, lost.Position = h(10), known(away)
	charges := []Charge{
		at(plug(h(-24), h(-23), AC, 10, 10, 10, 90), known(home.Position)), // the day before
		at(plug(h(0), h(2), AC, 16, 15, 20, 80), known(home.Position)),
		reconstructed, // no position: home takes it, as its cost
		at(plug(h(2), h(3), AC, 8, 8, 40, 50), known(work.Position)),
		noEnergy,
		at(plug(h(4), h(5), AC, 7, 7, 50, 60), known(away)),
		at(plug(h(5), h(6), DC, 40, 38, 20, 80), known(away)),
		lost,
		plug(h(11), h(12), DC, 30, 29, 20, 70), // DC without a position: never at home
	}
	tariff := func(lo, hi int64) Value[Cost] { return known(Cost{Min: lo, Max: hi, Source: CostTariff}) }
	costs := Costs{Charges: []Value[Cost]{
		tariff(1, 1), tariff(300, 400), tariff(200, 250), tariff(150, 150),
		{},
		{},
		known(Cost{Min: 2000, Max: 2000, Source: CostEntered}),
		{},
		{},
	}}
	s, err := Summarize(nil, charges, costs, []Place{home, empty, work}, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	want := ChargesByPlace{
		Places: []PlaceCharges{
			{home, PlaceStats{Count: 2, Reconstructed: 1, EnergySoCKWh: 28, Cost: CostSum{Min: 500, Max: 650}}},
			{work, PlaceStats{Count: 2, EnergySoCKWh: 8, EnergySoCUnknown: 1, Cost: CostSum{Min: 150, Max: 150, Unknown: 1}}},
		},
		AC:          PlaceStats{Count: 1, EnergySoCKWh: 7, Cost: CostSum{Unknown: 1}},
		DC:          PlaceStats{Count: 1, EnergySoCKWh: 40, Cost: CostSum{Min: 2000, Max: 2000, Entered: 1}},
		UnknownType: PlaceStats{Count: 1, Reconstructed: 1, EnergySoCKWh: 12, Cost: CostSum{Unknown: 1}},
		NoPosition:  PlaceStats{Count: 1, EnergySoCKWh: 30, Cost: CostSum{Unknown: 1}},
	}
	if got := s.ChargesByPlace; !reflect.DeepEqual(got, want) {
		t.Errorf("by place = %+v\nwant        %+v", got, want)
	}

	// Each group, picked, is the period's charges: the same sums, the orphans left out,
	// the parked intervals those of every event.
	costs.Orphans = []EnteredCost{{WindowAfter: h(1), AmountMinor: 900}}
	all, err := Summarize(nil, charges, costs, []Place{home, empty, work}, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		at   ChargesAt
		want PlaceStats
	}{
		{ChargesAt{Group: PlaceGroupPlace, PlaceID: "home"}, want.Places[0].PlaceStats},
		{ChargesAt{Group: PlaceGroupPlace, PlaceID: "work"}, want.Places[1].PlaceStats},
		{ChargesAt{Group: PlaceGroupPlace, PlaceID: "empty"}, PlaceStats{}},
		{ChargesAt{Group: PlaceGroupPlace, PlaceID: "deleted"}, PlaceStats{}},
		{ChargesAt{Group: PlaceGroupOutside}, PlaceStats{
			Count: 3, Reconstructed: 1, EnergySoCKWh: 59, Cost: CostSum{Min: 2000, Max: 2000, Unknown: 2, Entered: 1},
		}},
		{ChargesAt{Group: PlaceGroupNoPosition}, want.NoPosition},
	} {
		s, err := Summarize(nil, charges, costs, []Place{home, empty, work}, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, tt.at, DefaultParams())
		if err != nil {
			t.Fatal(err)
		}
		c := s.Totals.Charges
		got := PlaceStats{Count: c.Count, Reconstructed: c.Reconstructed, EnergySoCKWh: c.EnergySoCKWh, EnergySoCUnknown: c.EnergySoCUnknown, Cost: c.Cost}
		if !reflect.DeepEqual(got, tt.want) || c.Orphaned != (OrphanedCosts{}) {
			t.Errorf("%+v: charges = %+v, orphaned %+v; want %+v", tt.at, got, c.Orphaned, tt.want)
		}
		if s.Totals.Parked != all.Totals.Parked {
			t.Errorf("%+v: parked = %+v, want every event's %+v", tt.at, s.Totals.Parked, all.Totals.Parked)
		}
	}
	if all.Totals.Charges.Orphaned.Count != 1 {
		t.Errorf("orphaned = %+v, want the one of the period", all.Totals.Charges.Orphaned)
	}

	// Without places, every charge is outside, or without a position.
	s, err = Summarize(nil, charges, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.ChargesByPlace; len(got.Places) != 0 || got.AC.Count != 4 || got.NoPosition.Count != 2 {
		t.Errorf("without places = %+v", got)
	}
	if got := NoChargesByPlace(); got.Places == nil || got.AC.Count != 0 {
		t.Errorf("no charges = %+v", got)
	}
}

func TestSummarizeCharges(t *testing.T) {
	t1 := pt("2026-06-01 08:00")
	h := func(n int) time.Time { return t1.Add(time.Duration(n) * time.Hour) }
	for _, tt := range []struct {
		name    string
		charges []Charge
		want    ChargeStats
	}{
		{name: "no charge"},
		{
			name: "both energies, by type",
			charges: []Charge{
				plug(h(0), h(2), AC, 16, 15, 40, 60),
				plug(h(3), h(4), DC, 40, 38, 20, 70),
				plug(h(5), h(7), AC, 8, 7.5, 60, 70),
			},
			want: ChargeStats{
				Count: 3, EnergySoCKWh: 64, EnergyPowerKWh: 60.5,
				ChargingTime: Span{(2*115 + 55) * time.Minute, (2*125 + 65) * time.Minute},
				Cost:         CostSum{Unknown: 3}, // no cost given
				AC:           ChargeTypeStats{Count: 2, EnergySoCKWh: 24, ChargerHundredths: 2727, Estimated: 2, Cost: CostSum{Unknown: 2}},
				DC:           ChargeTypeStats{Count: 1, EnergySoCKWh: 40, ChargerHundredths: 4211, Estimated: 1, Cost: CostSum{Unknown: 1}},
			},
		},
		{
			// Only the SoC tells a reconstructed charge: no power, no type, no duration.
			name: "reconstructed charge",
			charges: []Charge{
				plug(h(0), h(2), AC, 16, 15, 40, 60),
				{
					DetectedAt: h(9), Reconstructed: true, Start: Bounds{h(3), h(9)}, End: Bounds{h(3), h(9)},
					EnergySoCKWh: val(20), StartSoC: val(55), EndSoC: val(80),
				},
			},
			want: ChargeStats{
				Count: 2, Reconstructed: 1, EnergySoCKWh: 36, EnergyPowerKWh: 15, EnergyPowerUnknown: 1,
				ChargingTime: Span{115 * time.Minute, 125 * time.Minute}, ChargingTimeUnknown: 1, Cost: CostSum{Unknown: 2},
				AC:          ChargeTypeStats{Count: 1, EnergySoCKWh: 16, ChargerHundredths: 1818, Estimated: 1, Cost: CostSum{Unknown: 1}},
				UnknownType: ChargeTypeStats{Count: 1, EnergySoCKWh: 20, ChargerHundredths: 2273, Estimated: 1, Cost: CostSum{Unknown: 1}},
			},
		},
		{
			name: "unknown energies and type",
			charges: []Charge{
				func() Charge {
					c := plug(h(0), h(2), DC, 0, 0, 40, 60)
					c.EnergySoCKWh, c.EnergyPowerKWh = unknown[float64](), unknown[float64]()
					return c
				}(),
				func() Charge {
					c := plug(h(3), h(4), "", 5, 5, 60, 66)
					c.Type = unknown[ChargeType]()
					return c
				}(),
			},
			want: ChargeStats{
				Count: 2, EnergySoCKWh: 5, EnergySoCUnknown: 1, EnergyPowerKWh: 5, EnergyPowerUnknown: 1,
				ChargingTime: Span{(115 + 55) * time.Minute, (125 + 65) * time.Minute}, Cost: CostSum{Unknown: 2},
				DC:          ChargeTypeStats{Count: 1, EnergySoCUnknown: 1, Cost: CostSum{Unknown: 1}},
				UnknownType: ChargeTypeStats{Count: 1, EnergySoCKWh: 5, ChargerHundredths: 568, Estimated: 1, Cost: CostSum{Unknown: 1}},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Summarize(nil, tt.charges, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Totals.Charges; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("charges = %+v\nwant      %+v", got, tt.want)
			}
		})
	}
}

// Costs sum by charge, known ones only, in the interval of the charge's Start.After;
// orphaned entered costs count apart, in the interval of their WindowAfter, never in the
// cost.
func TestSummarizeCosts(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-03 00:00")
	day1, day2 := pt("2026-06-01 20:00"), pt("2026-06-02 20:00")
	tariff := func(lo, hi int64) Value[Cost] { return known(Cost{Min: lo, Max: hi, Source: CostTariff}) }
	entered := func(n int64) Value[Cost] { return known(Cost{Min: n, Max: n, Source: CostEntered}) }
	charges := []Charge{
		plug(pt("2026-05-31 20:00"), pt("2026-05-31 23:00"), AC, 10, 10, 50, 70), // before the period
		plug(day1, day1.Add(3*time.Hour), AC, 20, 19, 40, 70),
		plug(day1.Add(4*time.Hour), day1.Add(6*time.Hour), DC, 30, 29, 20, 80), // after midnight: day 2
		plug(day2, day2.Add(time.Hour), AC, 5, 5, 60, 66),
		func() Charge {
			c := plug(day2.Add(2*time.Hour), day2.Add(3*time.Hour), "", 5, 5, 66, 72)
			c.Type = unknown[ChargeType]()
			return c
		}(),
	}
	costs := Costs{
		Charges: []Value[Cost]{entered(9999), tariff(476, 643), entered(1240), {}, tariff(0, 0)},
		Orphans: []EnteredCost{
			{WindowAfter: day1.Add(-time.Hour), AmountMinor: 700}, // day 1
			{WindowAfter: day2, AmountMinor: 300},                 // day 2
			{WindowAfter: from.Add(-time.Minute), AmountMinor: 5}, // before the period
			{WindowAfter: to, AmountMinor: 6},                     // after it
		},
	}
	s, err := Summarize(nil, charges, costs, nil, nil, nil, from, to, paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	type got struct {
		cost               CostSum
		orphaned           OrphanedCosts
		ac, dc, unknownTyp CostSum
	}
	of := func(c ChargeStats) got { return got{c.Cost, c.Orphaned, c.AC.Cost, c.DC.Cost, c.UnknownType.Cost} }
	for _, tt := range []struct {
		name string
		got  ChargeStats
		want got
	}{
		{"totals", s.Totals.Charges, got{
			cost:     CostSum{Min: 476 + 1240, Max: 643 + 1240, Unknown: 1, Entered: 1},
			orphaned: OrphanedCosts{Count: 2, AmountMinor: 1000},
			ac:       CostSum{Min: 476, Max: 643, Unknown: 1}, dc: CostSum{Min: 1240, Max: 1240, Entered: 1},
		}},
		{"day 1", s.Buckets[0].Charges, got{
			cost: CostSum{Min: 476, Max: 643}, orphaned: OrphanedCosts{Count: 1, AmountMinor: 700},
			ac: CostSum{Min: 476, Max: 643},
		}},
		{"day 2", s.Buckets[1].Charges, got{
			cost:     CostSum{Min: 1240, Max: 1240, Unknown: 1, Entered: 1},
			orphaned: OrphanedCosts{Count: 1, AmountMinor: 300},
			ac:       CostSum{Unknown: 1}, dc: CostSum{Min: 1240, Max: 1240, Entered: 1},
		}},
	} {
		if g := of(tt.got); g != tt.want {
			t.Errorf("%s: %+v\nwant %+v", tt.name, g, tt.want)
		}
	}

	// Fewer costs than charges: the others are unknown.
	s, err = Summarize(nil, charges, Costs{Charges: costs.Charges[:2]}, nil, nil, nil, from, to, paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if c := s.Totals.Charges.Cost; c != (CostSum{Min: 476, Max: 643, Unknown: 3}) {
		t.Errorf("cost = %+v", c)
	}
}

func TestSummarizeParked(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-03 00:00")
	evening, morning := pt("2026-06-01 18:00"), pt("2026-06-02 08:00") // trips end 18:05, start 08:00: 13 h 55
	const parked = 13*time.Hour + 55*time.Minute
	perDay := func(loss float64, d time.Duration) Value[float64] { return val(loss / d.Hours() * 24) }
	for _, tt := range []struct {
		name    string
		trips   []Trip
		charges []Charge
		params  func(*Params)
		want    ParkedStats
		perDay  []int // parked intervals by day
	}{
		{name: "no event: unknown rate", perDay: []int{0, 0}},
		{
			name:   "a single event",
			trips:  []Trip{drive(morning, morning.Add(time.Hour), 10, 2, 80, 78)},
			perDay: []int{0, 0},
		},
		{
			name: "drop overnight, counted on the day of the next event",
			trips: []Trip{
				drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72),
				drive(morning, morning.Add(time.Hour), 10, 2, 69, 67),
			},
			want:   ParkedStats{Intervals: 1, Time: parked, SoCLossPct: 3, SoCLossPctPerDay: perDay(3, parked)},
			perDay: []int{0, 1},
		},
		{
			name: "rise below MinChargeSoC is noise",
			trips: []Trip{
				drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72),
				drive(morning, morning.Add(time.Hour), 10, 2, 73.5, 71),
			},
			want:   ParkedStats{Intervals: 1, Time: parked, SoCLossPctPerDay: val(0)},
			perDay: []int{0, 1},
		},
		{
			name: "a larger threshold keeps a rise as noise",
			trips: []Trip{
				drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72),
				drive(morning, morning.Add(time.Hour), 10, 2, 74, 71),
			},
			params: func(p *Params) { p.MinChargeSoC = 3 },
			want:   ParkedStats{Intervals: 1, Time: parked, SoCLossPctPerDay: val(0)},
			perDay: []int{0, 1},
		},
		{
			// A rise of MinChargeSoC or more is a charge no event holds: the loss is
			// unknown, and its time is left out of the rate.
			name: "rise of MinChargeSoC: unknown loss",
			trips: []Trip{
				drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72),
				drive(morning, morning.Add(time.Hour), 10, 2, 74, 71),
				drive(morning.Add(14*time.Hour), morning.Add(15*time.Hour), 10, 2, 70, 68),
			},
			want: ParkedStats{
				Intervals: 2, Time: parked + 12*time.Hour + 55*time.Minute, SoCLossPct: 1, SoCLossUnknown: 1,
				SoCLossPctPerDay: perDay(1, 12*time.Hour+55*time.Minute),
			},
			perDay: []int{0, 2},
		},
		{
			// 3 points over 2 hours parked would be 36 % a day.
			name: "under MinParkedForRate: no rate",
			trips: []Trip{
				drive(morning, morning.Add(time.Hour), 10, 2, 74, 71),
				drive(morning.Add(3*time.Hour), morning.Add(4*time.Hour), 10, 2, 68, 66),
			},
			want:   ParkedStats{Intervals: 1, Time: 115 * time.Minute, SoCLossPct: 3},
			perDay: []int{0, 1},
		},
		{
			name: "unknown SoC at one end",
			trips: []Trip{
				func() Trip {
					tr := drive(evening.Add(-time.Hour), evening, 10, 2, 80, 0)
					tr.EndSoC = unknown[float64]()
					return tr
				}(),
				drive(morning, morning.Add(time.Hour), 10, 2, 69, 67),
			},
			want:   ParkedStats{Intervals: 1, Time: parked, SoCLossUnknown: 1},
			perDay: []int{0, 1},
		},
		{
			// The latest event before the period opens its first parked interval, and
			// counts nowhere else.
			name: "first interval from the event before the period",
			trips: []Trip{
				drive(pt("2026-05-31 17:00"), pt("2026-05-31 18:00"), 10, 2, 80, 72),
				drive(pt("2026-06-01 08:00"), pt("2026-06-01 09:00"), 10, 2, 70, 67),
			},
			want:   ParkedStats{Intervals: 1, Time: parked, SoCLossPct: 2, SoCLossPctPerDay: perDay(2, parked)},
			perDay: []int{1, 0},
		},
		{
			// Trips and charges together, given unsorted: trip, charge, trip. The 55
			// minutes after the charge are under MinParkedStop: their loss counts in the
			// total, not in the rate.
			name: "trips and charges in order of start",
			trips: []Trip{
				drive(morning.Add(4*time.Hour), morning.Add(5*time.Hour), 10, 2, 88, 85),
				drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72),
			},
			charges: []Charge{plug(morning, morning.Add(3*time.Hour), AC, 16, 15, 71, 90)},
			want: ParkedStats{
				Intervals: 2, Time: parked + 55*time.Minute, SoCLossPct: 3, SoCLossPctPerDay: perDay(1, parked),
			},
			perDay: []int{0, 2},
		},
		{
			name: "MinParkedStop 0: every interval in the rate",
			trips: []Trip{
				drive(morning.Add(4*time.Hour), morning.Add(5*time.Hour), 10, 2, 88, 85),
				drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72),
			},
			charges: []Charge{plug(morning, morning.Add(3*time.Hour), AC, 16, 15, 71, 90)},
			params:  func(p *Params) { p.MinParkedStop = 0 },
			want: ParkedStats{
				Intervals: 2, Time: parked + 55*time.Minute, SoCLossPct: 3, SoCLossPctPerDay: perDay(3, parked+55*time.Minute),
			},
			perDay: []int{0, 2},
		},
		{
			// Same start: the first detected comes first.
			name: "ties broken by detection",
			trips: []Trip{
				func() Trip {
					tr := drive(morning, morning.Add(time.Hour), 10, 2, 60, 55)
					tr.DetectedAt = morning.Add(20 * time.Minute)
					return tr
				}(),
				func() Trip {
					tr := drive(morning, morning.Add(10*time.Minute), 1, 0.5, 70, 61)
					tr.DetectedAt = morning.Add(10 * time.Minute)
					return tr
				}(),
			},
			// 61 → 60 over no time: bounds overlap, the parked time is 0.
			want:   ParkedStats{Intervals: 1, SoCLossPct: 1},
			perDay: []int{0, 1},
		},
		{
			name: "several days",
			trips: []Trip{
				drive(pt("2026-05-31 17:00"), pt("2026-05-31 18:00"), 10, 2, 80, 72),
				drive(pt("2026-06-01 08:00"), pt("2026-06-01 09:00"), 10, 2, 70, 67),
				drive(evening.Add(-time.Hour), evening, 10, 2, 67, 60),
				drive(morning, morning.Add(time.Hour), 10, 2, 57, 50),
			},
			want: ParkedStats{
				Intervals: 3, Time: 2*parked + 7*time.Hour + 55*time.Minute, SoCLossPct: 5,
				SoCLossPctPerDay: perDay(5, 2*parked+7*time.Hour+55*time.Minute),
			},
			perDay: []int{2, 1},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := DefaultParams()
			if tt.params != nil {
				tt.params(&p)
			}
			s, err := Summarize(tt.trips, tt.charges, Costs{}, nil, nil, nil, from, to, paris, BucketDay, ChargesAt{}, p)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Totals.Parked; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parked = %+v\nwant     %+v", got, tt.want)
			}
			var got []int
			for _, b := range s.Buckets {
				got = append(got, b.Parked.Intervals)
			}
			if !reflect.DeepEqual(got, tt.perDay) {
				t.Errorf("parked intervals by day = %v, want %v", got, tt.perDay)
			}
		})
	}
}

// history is a pseudo-random history of trips and charges across the changes of time
// of 2026, with unknown values and reconstructed events, and the costs of the charges:
// computed, entered or unknown, and orphaned entered costs.
func TestSummarizeOdometer(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-04 00:00")
	day := func(d int, h int) time.Time { return from.Add(time.Duration(24*(d-1)+h) * time.Hour) }
	trip := func(start time.Time, startKm, endKm float64) Trip {
		tr := drive(start, start.Add(time.Hour), endKm-startKm, 2, 80, 70)
		tr.StartOdometerKm, tr.EndOdometerKm = val(startKm), val(endKm)
		return tr
	}
	odo := func(start, end Value[float64]) OdometerStats {
		o := OdometerStats{StartKm: start, EndKm: end}
		if start.OK && end.OK {
			o.DistanceKm = val(end.V - start.V)
		}
		return o
	}
	none := unknown[float64]()
	for _, tt := range []struct {
		name    string
		trips   []Trip
		charges []Charge
		want    OdometerStats
		perDay  []OdometerStats
	}{
		{name: "no event: unknown", perDay: []OdometerStats{{}, {}, {}}},
		{
			// Between trips the car is parked: the odometer holds until the next one.
			name:  "carried over the days without a trip",
			trips: []Trip{trip(day(1, 8), 1000, 1012), trip(day(3, 8), 1012, 1050)},
			want:  odo(val(1000), val(1050)),
			perDay: []OdometerStats{
				odo(val(1000), val(1012)), odo(val(1012), val(1012)), odo(val(1012), val(1050)),
			},
		},
		{
			name:  "from the event before the period, a charge's",
			trips: []Trip{trip(day(2, 8), 1012, 1030)},
			charges: []Charge{func() Charge {
				c := plug(day(0, 20), day(0, 23), AC, 30, 31, 20, 80)
				c.OdometerKm = val(1012)
				return c
			}()},
			want: odo(val(1012), val(1030)),
			perDay: []OdometerStats{
				odo(val(1012), val(1012)), odo(val(1012), val(1030)), odo(val(1030), val(1030)),
			},
		},
		{
			// An imported trip may have none (Aximote's): the day stays unknown.
			name:   "a trip without odometers, then one with",
			trips:  []Trip{drive(day(1, 8), day(1, 9), 10, 2, 80, 70), trip(day(2, 8), 1012, 1030)},
			want:   odo(val(1012), val(1030)),
			perDay: []OdometerStats{{}, odo(val(1012), val(1030)), odo(val(1030), val(1030))},
		},
		{
			name: "an event after the period counts nowhere",
			trips: []Trip{
				trip(day(1, 8), 1000, 1012), trip(day(4, 8), 1012, 1100),
			},
			want: odo(val(1000), val(1012)),
			perDay: []OdometerStats{
				odo(val(1000), val(1012)), odo(val(1012), val(1012)), odo(val(1012), val(1012)),
			},
		},
		{
			name:   "start unknown, end known",
			trips:  []Trip{func() Trip { tr := trip(day(1, 8), 0, 1012); tr.StartOdometerKm = none; return tr }()},
			want:   odo(val(1012), val(1012)),
			perDay: []OdometerStats{odo(val(1012), val(1012)), odo(val(1012), val(1012)), odo(val(1012), val(1012))},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Summarize(tt.trips, tt.charges, Costs{}, nil, nil, nil, from, to, paris, BucketDay, ChargesAt{}, DefaultParams())
			if err != nil {
				t.Fatal(err)
			}
			if s.Totals.Odometer != tt.want {
				t.Errorf("totals = %+v, want %+v", s.Totals.Odometer, tt.want)
			}
			for i, b := range s.Buckets {
				if b.Odometer != tt.perDay[i] {
					t.Errorf("day %d = %+v, want %+v", i+1, b.Odometer, tt.perDay[i])
				}
			}
		})
	}
}

func history(seed uint64) ([]Trip, []Charge, Costs) {
	r := rand.New(rand.NewPCG(seed, seed)) //nolint:gosec // reproducible test data
	maybe := func(v float64) Value[float64] {
		if r.IntN(8) == 0 {
			return Value[float64]{}
		}
		return val(v)
	}
	var trips []Trip
	var charges []Charge
	var costs Costs
	odometer := 20000.0
	t := pt("2026-02-20 06:00")
	for t.Before(pt("2026-11-10 00:00")) {
		t = t.Add(time.Duration(1+r.IntN(20*60)) * time.Minute)
		end := t.Add(time.Duration(5+r.IntN(120)) * time.Minute)
		start, stop := within(t, r.IntN(6)), within(end, r.IntN(6))
		reconstructed := r.IntN(10) == 0
		if reconstructed {
			start, stop = Bounds{t, end}, Bounds{t, end}
		}
		if r.IntN(4) == 0 {
			var typ Value[ChargeType]
			switch r.IntN(3) {
			case 0:
				typ = known(AC)
			case 1:
				typ = known(DC)
			}
			charges = append(charges, Charge{
				DetectedAt: start.Before, Reconstructed: reconstructed, Start: start, End: stop, Type: typ,
				StartSoC: maybe(20 + float64(r.IntN(30))), EndSoC: maybe(60 + float64(r.IntN(30))),
				EnergySoCKWh: maybe(r.Float64() * 50), EnergyPowerKWh: maybe(r.Float64() * 50),
				OdometerKm: val(odometer),
			})
			var cost Value[Cost]
			if r.IntN(5) > 0 {
				lo := int64(r.IntN(2000))
				cost = known(Cost{Min: lo, Max: lo + int64(r.IntN(300)), Source: []CostSource{CostTariff, CostEntered}[r.IntN(2)]})
			}
			costs.Charges = append(costs.Charges, cost)
			if r.IntN(6) == 0 {
				costs.Orphans = append(costs.Orphans, EnteredCost{WindowAfter: start.After, WindowBefore: stop.Before, AmountMinor: int64(r.IntN(3000))})
			}
		} else {
			tr := Trip{
				DetectedAt: start.Before, Reconstructed: reconstructed, Start: start, End: stop,
				StartSoC: maybe(40 + float64(r.IntN(50))), EndSoC: maybe(30 + float64(r.IntN(40))),
				DistanceKm: maybe(float64(r.IntN(80))), EnergyKWh: maybe(r.Float64() * 15),
			}
			tr.StartOdometerKm = val(odometer)
			odometer += tr.DistanceKm.V
			tr.EndOdometerKm = val(odometer)
			trips = append(trips, tr)
			var cost Value[TripCost]
			if r.IntN(5) > 0 {
				lo := int64(r.IntN(500))
				cost = known(TripCost{Min: lo, Max: lo + int64(r.IntN(50))})
			}
			costs.Trips = append(costs.Trips, cost)
		}
		t = end
	}
	return trips, charges, costs
}

// Every event counts once, whatever the split: the totals are the sum of the intervals,
// and do not depend on the split.
func TestSummarizeTotalsAreSums(t *testing.T) {
	from, to := pt("2026-03-01 00:00"), pt("2026-11-01 00:00")
	for seed := range uint64(4) {
		trips, charges, costs := history(seed)
		none, err := Summarize(trips, charges, costs, nil, nil, nil, from, to, paris, BucketNone, ChargesAt{}, DefaultParams())
		if err != nil {
			t.Fatal(err)
		}
		if c := none.Totals.Charges; none.Totals.Trips.Count == 0 || c.Count == 0 || none.Totals.Parked.Intervals == 0 ||
			c.Cost.Entered == 0 || c.Cost.Unknown == 0 || c.Orphaned.Count == 0 || none.Totals.Trips.Cost.Unknown == 0 {
			t.Fatalf("seed %d: empty history %+v", seed, none.Totals)
		}
		for _, bucket := range []Bucket{BucketDay, BucketWeek, BucketMonth} {
			s, err := Summarize(trips, charges, costs, nil, nil, nil, from, to, paris, bucket, ChargesAt{}, DefaultParams())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(s.Totals, none.Totals) {
				t.Errorf("seed %d, %s: totals = %+v, want %+v", seed, bucket, s.Totals, none.Totals)
			}
			var sum Stats
			var odometer float64
			for i, b := range s.Buckets {
				if i > 0 && !b.Start.Equal(s.Buckets[i-1].End) {
					t.Errorf("seed %d, %s: gap before %s", seed, bucket, b.Start)
				}
				if i > 0 && b.Odometer.StartKm != s.Buckets[i-1].Odometer.EndKm {
					t.Errorf("seed %d, %s: odometer at %s = %+v, the previous one ended at %+v",
						seed, bucket, b.Start, b.Odometer.StartKm, s.Buckets[i-1].Odometer.EndKm)
				}
				addNumbers(reflect.ValueOf(&sum).Elem(), reflect.ValueOf(b.Stats))
				odometer += b.Odometer.DistanceKm.V
			}
			if got, want := odometer, none.Totals.Odometer.DistanceKm; !want.OK || math.Abs(got-want.V) > 1e-6 {
				t.Errorf("seed %d, %s: odometer's distance of the intervals %g, total %+v", seed, bucket, got, want)
			}
			checkSums(t, fmt.Sprintf("seed %d, %s", seed, bucket), reflect.ValueOf(sum), reflect.ValueOf(s.Totals))
		}
	}
}

// isValue tells a Value apart: an average, or a value of a reading, never a sum.
func isValue(t reflect.Type) bool { return strings.HasPrefix(t.Name(), "Value[") }

// addNumbers adds the counts, sums and durations of b to a, leaving averages out.
func addNumbers(a, b reflect.Value) {
	switch {
	case isValue(a.Type()):
	case a.Kind() == reflect.Struct:
		for i := range a.NumField() {
			addNumbers(a.Field(i), b.Field(i))
		}
	case a.CanInt():
		a.SetInt(a.Int() + b.Int())
	case a.CanFloat():
		a.SetFloat(a.Float() + b.Float())
	}
}

// checkSums compares the counts, sums and durations of got and want, floats within
// rounding.
func checkSums(t *testing.T, path string, got, want reflect.Value) {
	t.Helper()
	switch {
	case isValue(got.Type()):
	case got.Kind() == reflect.Struct:
		for i := range got.NumField() {
			checkSums(t, path+"."+got.Type().Field(i).Name, got.Field(i), want.Field(i))
		}
	case got.CanInt():
		if got.Int() != want.Int() {
			t.Errorf("%s: sum of intervals %d, total %d", path, got.Int(), want.Int())
		}
	case got.CanFloat():
		if math.Abs(got.Float()-want.Float()) > 1e-6 {
			t.Errorf("%s: sum of intervals %g, total %g", path, got.Float(), want.Float())
		}
	}
}

// The power lost while parked rests on the capacity of the event before, else after, and
// the time asleep on the sleep states read within the interval's sure part.
func TestSummarizeParkedPowerAndSleep(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-03 00:00")
	evening, morning := pt("2026-06-01 18:00"), pt("2026-06-02 08:00") // parked from 18:05 to 08:00
	const parked = 13*time.Hour + 55*time.Minute
	cap75 := known(Capacity{KWh: 75, Source: CapacityCatalogNet})
	withCap := func(tr Trip, c Value[Capacity]) Trip { tr.Capacity = c; return tr }
	sleep := []SleepSpan{
		{From: evening.Add(-2 * time.Hour), To: evening, Asleep: true},                           // before: driving
		{From: evening.Add(5 * time.Minute), To: evening.Add(125 * time.Minute)},                 // 2 h awake
		{From: evening.Add(130 * time.Minute), To: morning.Add(-50 * time.Minute), Asleep: true}, // 11 h asleep
		{From: morning.Add(-30 * time.Minute), To: morning.Add(time.Hour)},                       // 30 min within
	}
	const read, asleep = 13*time.Hour + 30*time.Minute, 11 * time.Hour
	share := val(asleep.Seconds() / read.Seconds())
	perDay := val(3 / parked.Hours() * 24)
	power := val(3 * 75.0 / 100 * 1000 / parked.Hours())
	for _, tt := range []struct {
		name         string
		before, next Value[Capacity]
		sleep        []SleepSpan
		want         ParkedStats
	}{
		{
			name: "the capacity of the event before", before: cap75, sleep: sleep,
			want: ParkedStats{
				Intervals: 1, Time: parked, SoCLossPct: 3, SoCLossPctPerDay: perDay, PowerW: power,
				SleepRead: read, Asleep: asleep, AsleepShare: share,
			},
		},
		{
			name: "else the one after", next: cap75,
			want: ParkedStats{Intervals: 1, Time: parked, SoCLossPct: 3, SoCLossPctPerDay: perDay, PowerW: power},
		},
		{
			name: "without a capacity, no power",
			want: ParkedStats{Intervals: 1, Time: parked, SoCLossPct: 3, SoCLossPctPerDay: perDay},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			trips := []Trip{
				withCap(drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72), tt.before),
				withCap(drive(morning, morning.Add(time.Hour), 10, 2, 69, 67), tt.next),
			}
			s, err := Summarize(trips, nil, Costs{}, nil, tt.sleep, nil, from, to, paris, BucketDay, ChargesAt{}, DefaultParams())
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Totals.Parked; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parked = %+v\nwant     %+v", got, tt.want)
			}
			if got := s.Buckets[1].Parked; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parked on its day = %+v\nwant     %+v", got, tt.want)
			}
		})
	}

	// An unknown loss leaves the interval out of the power, as of the rate.
	trips := []Trip{
		withCap(drive(evening.Add(-time.Hour), evening, 10, 2, 80, 72), cap75),
		withCap(drive(morning, morning.Add(time.Hour), 10, 2, 90, 88), cap75),
	}
	s, err := Summarize(trips, nil, Costs{}, nil, nil, nil, from, to, paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Totals.Parked; p.PowerW.OK || p.AsleepShare.OK || p.SoCLossUnknown != 1 {
		t.Errorf("parked = %+v", p)
	}
}

// Only the stops of MinParkedStop or more count in the rate and the power, and in the
// time MinParkedForRate asks; the others count in the total loss.
func TestSummarizeParkedMinStop(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-04 00:00")
	cap75 := known(Capacity{KWh: 75, Source: CapacityCatalogNet})
	type stop struct {
		d    time.Duration
		loss float64
	}
	// trips drives a short trip after each stop, from 75 %, losing the stop's points
	// parked: each trip ends within 5 minutes after start+10 min, the next starts after
	// the stop.
	trips := func(stops ...stop) []Trip {
		t0, soc := pt("2026-06-01 06:00"), 75.0
		out := []Trip{}
		tr := drive(t0, t0.Add(10*time.Minute), 1, 0.2, soc, soc)
		tr.Capacity = cap75
		out = append(out, tr)
		for _, st := range stops {
			t0 = t0.Add(15*time.Minute + st.d)
			soc -= st.loss
			tr := drive(t0, t0.Add(10*time.Minute), 1, 0.2, soc, soc)
			tr.Capacity = cap75
			out = append(out, tr)
		}
		return out
	}
	perDay := func(loss float64, d time.Duration) Value[float64] { return val(loss / d.Hours() * 24) }
	power := func(loss float64, d time.Duration) Value[float64] { return val(loss * 75 / 100 * 1000 / d.Hours()) }
	for _, tt := range []struct {
		name  string
		stops []stop
		want  ParkedStats
	}{
		{
			name:  "a long stop and a short one: the short one in the total only",
			stops: []stop{{13 * time.Hour, 2}, {time.Hour, 1}},
			want: ParkedStats{
				Intervals: 2, Time: 14 * time.Hour, SoCLossPct: 3,
				SoCLossPctPerDay: perDay(2, 13*time.Hour), PowerW: power(2, 13*time.Hour),
			},
		},
		{
			// 12 hours parked, but 7 of them in stops that count: no rate.
			name:  "7 hours and 5 hours: no rate",
			stops: []stop{{7 * time.Hour, 1}, {5 * time.Hour, 1}},
			want:  ParkedStats{Intervals: 2, Time: 12 * time.Hour, SoCLossPct: 2},
		},
		{
			name:  "two stops of exactly 6 hours",
			stops: []stop{{6 * time.Hour, 1}, {6 * time.Hour, 1}},
			want: ParkedStats{
				Intervals: 2, Time: 12 * time.Hour, SoCLossPct: 2,
				SoCLossPctPerDay: perDay(2, 12*time.Hour), PowerW: power(2, 12*time.Hour),
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Summarize(trips(tt.stops...), nil, Costs{}, nil, nil, nil, from, to, paris, BucketNone, ChargesAt{}, DefaultParams())
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Totals.Parked; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parked = %+v\nwant     %+v", got, tt.want)
			}
		})
	}
}

// ParkedStops lists the intervals Summarize counts, each with its events and its figures.
func TestParkedStops(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-03 00:00")
	cap75 := known(Capacity{KWh: 75, Source: CapacityCatalogNet})
	before := drive(pt("2026-05-31 17:00"), pt("2026-05-31 18:00"), 10, 2, 80, 72) // opens the first
	before.Capacity = cap75
	morning := drive(pt("2026-06-01 08:00"), pt("2026-06-01 09:00"), 10, 2, 70, 66)
	morning.OutsideTempC = val(10)
	charge := plug(pt("2026-06-01 10:00"), pt("2026-06-01 11:00"), AC, 10, 10, 66, 80)
	charge.OutsideTempC = val(14)
	after := drive(pt("2026-06-03 08:00"), pt("2026-06-03 09:00"), 10, 2, 79, 70) // after the period
	trips, charges := []Trip{after, morning, before}, []Charge{charge}
	sleep := []SleepSpan{{From: pt("2026-05-31 20:00"), To: pt("2026-06-01 06:00"), Asleep: true}}

	got := ParkedStops(trips, charges, sleep, nil, from, to, DefaultParams())
	night := 13*time.Hour + 55*time.Minute // 18:05 → 08:00
	want := []ParkedStop{
		{
			From: pt("2026-05-31 18:05"), To: pt("2026-06-01 08:00"), Time: night,
			StartSoC: val(72), EndSoC: val(70), LossPct: val(2), LossKWh: val(1.5), PowerW: val(1500 / night.Hours()),
			SleepRead: 10 * time.Hour, Asleep: 10 * time.Hour, TempC: val(10), Rated: true,
			Before: EventRef{Index: 2}, After: EventRef{Index: 1},
		},
		{
			// 09:05 → 10:00: under MinParkedStop; no capacity on either side.
			From: pt("2026-06-01 09:05"), To: pt("2026-06-01 10:00"), Time: 55 * time.Minute,
			StartSoC: val(66), EndSoC: val(66), LossPct: val(0), TempC: val(12),
			Before: EventRef{Index: 1}, After: EventRef{Charge: true},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stops\n got %+v\nwant %+v", got, want)
	}
	// The same intervals as the statistics count.
	s, err := Summarize(trips, charges, Costs{}, nil, sleep, nil, from, to, paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Totals.Parked; p.Intervals != len(got) || p.SoCLossPct != 2 || p.Time != night+55*time.Minute {
		t.Errorf("parked %+v", p)
	}
}

// A parked interval takes the mean temperature of the observed events around it, those
// that tell one; without, it is left out.
func TestSummarizeParkedByTemperature(t *testing.T) {
	h := func(n int) time.Time { return pt("2026-06-01 00:00").Add(time.Duration(n) * time.Hour) }
	temp := func(tr Trip, c float64) Trip { tr.OutsideTempC = val(c); return tr }
	reconstructed := temp(drive(h(9), h(10), 10, 2, 73, 71), 20)
	reconstructed.Reconstructed = true
	charge := plug(h(12), h(13), AC, 10, 10, 70, 85)
	charge.OutsideTempC = val(12)
	trips := []Trip{
		temp(drive(h(-24), h(-23), 10, 2, 90, 80), 30), // opens the first interval only
		temp(drive(h(0), h(1), 10, 2, 79, 78), -3),
		temp(drive(h(3), h(4), 10, 2, 77, 76), -1), // after an interval of -3 and -1
		drive(h(6), h(7), 10, 2, 75, 74),           // after one of -1 alone
		reconstructed,                              // after one without a temperature
	}
	s, err := Summarize(trips, []Charge{charge}, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	got := s.ParkedByTemperature
	var bands []string
	for _, b := range got.Bands {
		bands = append(bands, fmt.Sprintf("%g:%d", b.MinC, b.Intervals))
	}
	// The first interval, from the day before, is at 13.5 °C; the last at 12 °C, after
	// a reconstructed trip.
	if want := []string{"-5:2", "0:0", "5:0", "10:2"}; !reflect.DeepEqual(bands, want) || got.LeftOut != 1 {
		t.Errorf("bands %v, left out %d; want %v, 1", bands, got.LeftOut, want)
	}
	if b := got.Bands[0]; b.SoCLossPct != 2 || b.Time != 2*115*time.Minute {
		t.Errorf("band -5 = %+v", b)
	}
}

// The observed charges spread by their outside temperature, AC apart from DC, with their
// mean power over their charging time.
func TestSummarizeChargesByTemperature(t *testing.T) {
	h := func(n int) time.Time { return pt("2026-06-01 00:00").Add(time.Duration(n) * time.Hour) }
	temp := func(c Charge, t float64) Charge { c.OutsideTempC = val(t); return c }
	noPower := temp(plug(h(6), h(7), AC, 5, 0, 30, 40), 7)
	noPower.EnergyPowerKWh = unknown[float64]()
	untyped := temp(plug(h(8), h(9), AC, 5, 5, 40, 50), 1)
	untyped.Type = unknown[ChargeType]()
	reconstructed := temp(plug(h(10), h(11), AC, 5, 5, 50, 60), 1)
	reconstructed.Reconstructed = true
	charges := []Charge{
		temp(plug(h(0), h(1), AC, 10, 11, 20, 35), 2),
		temp(plug(h(2), h(3), DC, 30, 33, 10, 60), 3),
		noPower,
		untyped,
		reconstructed,
		plug(h(12), h(13), AC, 5, 5, 60, 70), // a vehicle that tells no temperature
	}
	s, err := Summarize(nil, charges, Costs{}, nil, nil, nil, pt("2026-06-01 00:00"), pt("2026-06-02 00:00"), paris, BucketNone, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	// Each charge lasts an hour, known within 5 minutes at both ends: 55 to 65 minutes.
	power := func(kwh float64) Value[Rate] {
		return known(Rate{Min: kwh / (65 * time.Minute).Hours(), Max: val(kwh / (55 * time.Minute).Hours())})
	}
	want := ChargesByTemperature{
		Bands: []ChargeBand{
			{MinC: 0, Count: 3, AC: ChargeBandType{Count: 1, EnergyPowerKWh: 11, PowerKW: power(11)}, DC: ChargeBandType{Count: 1, EnergyPowerKWh: 33, PowerKW: power(33)}},
			{MinC: 5, Count: 1, AC: ChargeBandType{Count: 1}},
		},
		LeftOut: 2,
	}
	if got := s.ChargesByTemperature; !reflect.DeepEqual(got, want) {
		t.Errorf("by temperature = %+v\nwant             %+v", got, want)
	}
}

func TestSleepSpans(t *testing.T) {
	at := func(n int) time.Time { return pt("2026-06-01 00:00").Add(time.Duration(n) * time.Minute) }
	state := func(f, c int, st SleepState) Record {
		return Record{FetchedAt: at(f), CheckedAt: at(c), Snapshot: Snapshot{Covers: FieldSleep, Sleep: Some(st, time.Time{})}}
	}
	untold := state(100, 110, Awake)
	untold.Snapshot.Sleep = Value[SleepState]{}
	other := state(110, 120, Asleep)
	other.Snapshot.Covers = FieldSoC
	spans := SleepSpans([]Record{
		state(30, 90, Offline),
		state(0, 20, Awake),
		state(25, 25, Asleep), // seen once: no time, kept for the instant
		state(60, 95, Asleep), // another source over the same time counts it once
		untold, other,
	})
	want := []SleepSpan{
		{From: at(0), To: at(20), State: Awake},
		{From: at(25), To: at(25), State: Asleep, Asleep: true},
		{From: at(30), To: at(90), State: Offline, Asleep: true},
		{From: at(90), To: at(95), State: Asleep, Asleep: true},
	}
	if !reflect.DeepEqual(spans, want) {
		t.Fatalf("spans %+v\nwant  %+v", spans, want)
	}
	if read, asleep := sleepWithin(spans, at(10), at(40)); read != 20*time.Minute || asleep != 10*time.Minute {
		t.Errorf("within: read %s, asleep %s", read, asleep)
	}
	if read, _ := sleepWithin(spans, at(95), at(200)); read != 0 {
		t.Errorf("after: read %s", read)
	}
}

func TestSleepStretches(t *testing.T) {
	at := func(n int) time.Time { return pt("2026-06-01 00:00").Add(time.Duration(n) * time.Minute) }
	span := func(f, c int, st SleepState) SleepSpan {
		return SleepSpan{From: at(f), To: at(c), State: st, Asleep: st != Awake}
	}
	got := SleepStretches([]SleepSpan{
		span(0, 20, Awake),      // cut at the window's start
		span(30, 40, Awake),     // joined: the same state, 10 minutes after
		span(40, 60, Asleep),    // another state
		span(60, 70, Offline),   // another state again, though the vehicle is not read either
		span(200, 230, Offline), // more than the gap after: a stretch of its own
		span(240, 300, Offline), // joined, then cut at the window's end
		span(300, 310, Awake),   // after the window
	}, at(10), at(260), 30*time.Minute)
	want := []SleepSpan{
		span(10, 40, Awake),
		span(40, 60, Asleep),
		span(60, 70, Offline),
		span(200, 260, Offline),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stretches %+v\nwant       %+v", got, want)
	}
}

func TestSleepStretchesKeepAReadingApart(t *testing.T) {
	at := func(n int) time.Time { return pt("2026-06-01 00:00").Add(time.Duration(n) * time.Minute) }
	span := func(f, c int, st SleepState) SleepSpan {
		return SleepSpan{From: at(f), To: at(c), State: st, Asleep: st != Awake}
	}
	// Asleep, read awake once, asleep again: two stretches, the awake one of no time
	// drawn nowhere.
	got := SleepStretches([]SleepSpan{
		span(0, 20, Asleep),
		span(25, 25, Awake),
		span(30, 50, Asleep),
		span(55, 55, Asleep), // read once more, asleep: it lengthens the stretch
	}, at(0), at(100), 30*time.Minute)
	want := []SleepSpan{span(0, 20, Asleep), span(30, 55, Asleep)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stretches %+v\nwant       %+v", got, want)
	}
}

func TestParkedChargeHistory(t *testing.T) {
	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return from.Add(time.Duration(n) * time.Hour) }
	capacity := known(Capacity{KWh: 60, Source: CapacityCatalogNet})
	session := func(n int, km float64) Charge {
		return ChargeSession{
			Start: h(n), End: h(n + 1), StartSoC: val(40), EndSoC: val(80), OdometerKm: val(km),
		}.Imported("bmw", capacity, h(40))
	}
	// The drives between the charges and before collection started are missing.
	charges := []Charge{session(24, 1200), session(0, 1000)}
	first := drive(h(48), h(49).Add(-5*time.Minute), 10, 6, 50, 40)
	first.StartOdometerKm, first.OutsideTempC, first.Capacity = val(1350), val(10), capacity
	trips := []Trip{first, drive(h(73), h(74), 10, 6, 38, 28)}
	p := DefaultParams()
	for _, tt := range []struct {
		start   time.Time
		charges int
	}{{from, 2}, {h(48), 0}} {
		start := tt.start
		stops := ParkedStops(trips, charges, nil, nil, start, h(96), p)
		if len(stops) != 1 || !stops[0].From.Equal(h(49)) || stops[0].LossPct != val(2) || !stops[0].Rated {
			t.Fatalf("from %v: stops %+v", start, stops)
		}
		if windows := ClimateWindows(trips, charges, start, h(96), p); len(windows) != 1 || !windows[0].From.Equal(h(49).Add(p.ParkedClimateMargin)) {
			t.Errorf("climate windows %+v", windows)
		}
		s, err := Summarize(trips, charges, Costs{}, nil, nil, nil, start, h(96), time.UTC, BucketDay, ChargesAt{}, p)
		if err != nil {
			t.Fatal(err)
		}
		want := ParkedStats{Intervals: 1, Time: 24 * time.Hour, SoCLossPct: 2, SoCLossPctPerDay: val(2), PowerW: val(50)}
		if s.Totals.Parked != want || s.Totals.Trips.Count != 2 || s.Totals.Charges.Count != tt.charges {
			t.Errorf("totals %+v", s.Totals)
		}
		for _, b := range s.Buckets {
			var expected ParkedStats
			if b.Start.Equal(h(72)) {
				expected = want
			}
			if b.Parked != expected {
				t.Errorf("bucket %+v", b)
			}
		}
		if by := s.ParkedByTemperature; by.LeftOut != 0 || len(by.Bands) != 1 || by.Bands[0].ParkedStats != want {
			t.Errorf("by temperature %+v", by)
		}
	}
}

func TestParkedImportedOdometers(t *testing.T) {
	from, to := pt("2026-06-01 00:00"), pt("2026-06-03 00:00")
	a := drive(from, from.Add(time.Hour), 10, 6, 90, 80)
	b := drive(from.Add(16*time.Hour), from.Add(17*time.Hour), 20, 6, 79, 69)
	a.Import, b.Import = known(Import{Source: "teslamate"}), known(Import{Source: "teslamate"})
	a.StartOdometerKm, b.EndOdometerKm = val(90), val(120)
	for _, tt := range []struct {
		end, start Value[float64]
		want       int
	}{
		{val(100), val(100), 1},
		{val(100), val(110), 0},
		{unknown[float64](), val(100), 0},
		{val(100), unknown[float64](), 0},
		{unknown[float64](), unknown[float64](), 0},
	} {
		a.EndOdometerKm, b.StartOdometerKm = tt.end, tt.start
		if got := ParkedStops([]Trip{a, b}, nil, nil, nil, from, to, DefaultParams()); len(got) != tt.want {
			t.Errorf("odometers %+v to %+v: stops %+v", tt.end, tt.start, got)
		}
	}
}

func TestChargerTotalsCompareOnlyAlignedSessions(t *testing.T) {
	from := pt("2026-06-01 00:00")
	c := plug(from.Add(time.Hour), from.Add(2*time.Hour), AC, 8, 7, 30, 40)
	c.EnergyGridKWh = known(10.)
	c.ChargerWindowMatches, c.ChargerSoCMatches = true, true
	partial := c
	partial.ChargerWindowMatches = false
	partial.EnergyGridKWh = known(15.)
	missing := c
	missing.EnergyGridKWh = Value[float64]{}
	s, err := Summarize(nil, []Charge{c, partial, missing}, Costs{}, nil, nil, nil, from, from.Add(48*time.Hour), paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	want := ChargerTotals{Sessions: 2, DeliveredHundredths: 2500, Comparable: 1, ComparableKWh: 10, LossesKWh: 2, Estimated: true}
	if s.Totals.Charges.Charger != want || s.Buckets[0].Charges.Charger != want || s.Buckets[1].Charges.Charger != (ChargerTotals{}) {
		t.Fatalf("charger totals: %+v", s.Totals.Charges.Charger)
	}
}

func TestChargerTotalsByType(t *testing.T) {
	start := pt("2026-03-01 10:00")
	c := plug(start, start.Add(time.Hour), AC, 8, 7, 10, 20)
	maker := c
	maker.EnergyGridKWh = val(9.123)
	selected := maker
	selected.Measurement.Selected = &ChargingMeasurement{KWh: 10.456}
	params := DefaultCostParams()
	params.EfficiencyAC = .8
	s, err := Summarize(nil, []Charge{c, maker, selected}, Costs{Params: params}, nil, nil, nil, start.Add(-time.Hour), start.Add(2*time.Hour), paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if a := s.Totals.Charges.AC; a.ChargerHundredths != 2958 || a.Measured != 2 || a.Estimated != 1 {
		t.Fatalf("charger totals: %+v", a)
	}
}

func TestMeasuredDeliveryRoundingAndUnavailableReadings(t *testing.T) {
	from := pt("2026-06-01 00:00")
	c := plug(from.Add(time.Hour), from.Add(2*time.Hour), AC, 8, 7, 30, 40)
	c.EnergyGridKWh = known(10.456)
	c.ChargerWindowMatches, c.ChargerSoCMatches = true, true
	unavailable := c
	unavailable.Measurement.Reason = "unavailable"
	s, err := Summarize(nil, []Charge{c, c, unavailable}, Costs{}, nil, nil, nil, from, from.Add(24*time.Hour), paris, BucketDay, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []ChargeStats{s.Totals.Charges, s.Buckets[0].Charges} {
		m := v.Charger
		if v.Count != 3 || v.AC.Measured != 2 || m.Sessions != 2 || m.DeliveredHundredths != 2092 || m.DeliveredHundredths != v.AC.ChargerHundredths || m.Comparable != 2 || m.ComparableKWh != 20.912 || math.Abs(m.LossesKWh-4.912) > 1e-9 {
			t.Fatalf("measured totals: %+v", v)
		}
	}
}
