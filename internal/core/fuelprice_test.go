package core

import (
	"slices"
	"testing"
	"time"
)

func TestWeekOf(t *testing.T) {
	stockholm := time.FixedZone("", 3600)
	for _, tt := range []struct{ at, want time.Time }{
		{time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 27, 23, 59, 59, 0, time.UTC), time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)},
		{time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 28, 0, 30, 0, 0, stockholm), time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)},
	} {
		if got := WeekOf(tt.at); !got.Equal(tt.want) {
			t.Errorf("%v: %v, want %v", tt.at, got, tt.want)
		}
	}
}

func TestFuelLists(t *testing.T) {
	if !slices.IsSorted(FuelCountries()) || len(FuelCountries()) != 27 || !slices.IsSorted(FuelCurrencies()) {
		t.Errorf("%v, %v", FuelCountries(), FuelCurrencies())
	}
	for _, c := range FuelCurrencies() {
		if _, ok := CurrencyOf(c); !ok {
			t.Errorf("%s is no accepted currency", c)
		}
	}
}
