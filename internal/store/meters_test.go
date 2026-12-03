package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"runsten/internal/api"
	"runsten/internal/core"
)

func TestMeterReadings(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	place, err := s.CreatePlace(ctx, a, work())
	if err != nil {
		t.Fatal(err)
	}
	nov := time.Date(2026, 11, 1, 8, 30, 15, 0, time.FixedZone("CET", 3600))
	dec := nov.AddDate(0, 1, 0)

	if rs, err := s.MeterReadings(ctx, a, place); err != nil || len(rs) != 0 {
		t.Fatalf("none: %v, %v", rs, err)
	}
	// Added in any order, listed the oldest first, the index to the thousandth.
	second, err := s.AddMeterReading(ctx, a, place, core.MeterReading{At: dec, IndexKWh: 1300.25})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.AddMeterReading(ctx, a, place, core.MeterReading{At: nov.Add(400 * time.Millisecond), IndexKWh: 1000.125})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := s.MeterReadings(ctx, a, place)
	if err != nil || len(rs) != 2 {
		t.Fatalf("readings: %v, %v", rs, err)
	}
	if rs[0].ID != first || !rs[0].At.Equal(nov) || rs[0].At.Location() != time.UTC || rs[0].IndexKWh != 1000.125 ||
		rs[1].ID != second || rs[1].IndexKWh != 1300.25 {
		t.Errorf("readings: %+v", rs)
	}
	if _, err := s.AddMeterReading(ctx, a, place, core.MeterReading{At: dec, IndexKWh: 1}); !errors.Is(err, api.ErrMeterReadingTaken) {
		t.Errorf("same time: %v", err)
	}

	// Another account sees neither the place nor its readings.
	if rs, err := s.MeterReadings(ctx, b, place); err != nil || len(rs) != 0 {
		t.Errorf("another account's: %v, %v", rs, err)
	}
	if _, err := s.AddMeterReading(ctx, b, place, core.MeterReading{At: nov, IndexKWh: 1}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("add to another account's: %v", err)
	}
	if err := s.DeleteMeterReading(ctx, b, place, first); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("delete another account's: %v", err)
	}

	if err := s.DeleteMeterReading(ctx, a, place, first); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMeterReading(ctx, a, place, first); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
	// The place's deletion takes its readings.
	if err := s.DeletePlace(ctx, a, place); err != nil {
		t.Fatal(err)
	}
	if rs, err := s.MeterReadings(ctx, a, place); err != nil || len(rs) != 0 {
		t.Errorf("after the place: %v, %v", rs, err)
	}
}

func TestMeterReadingLimit(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token", "YV1AAAAAAAAAAAAA1")
	place, err := s.CreatePlace(ctx, a, work())
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range api.MaxMeterReadings {
		if _, err := s.AddMeterReading(ctx, a, place, core.MeterReading{At: t0.Add(time.Duration(i) * time.Hour), IndexKWh: float64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddMeterReading(ctx, a, place, core.MeterReading{At: t0.Add(-time.Hour)}); !errors.Is(err, api.ErrTooManyMeterReadings) {
		t.Errorf("over the cap: %v", err)
	}
}
