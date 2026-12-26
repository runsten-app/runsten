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

func TestRefuelEstimate(t *testing.T) {
	r := Refuel{LevelBeforeL: 10, LevelAfterL: 50, BurnedL: val(2.5)}
	a := FuelAverage{PerLitre: 1.6789}
	for currency, want := range map[string]int64{"EUR": 7135, "ISK": 71} {
		c, _ := CurrencyOf(currency)
		if got := r.Estimate(a, c); got != (RefuelEstimate{want, a}) {
			t.Errorf("%s: %+v, want %d", currency, got, want)
		}
	}
}

// A corrected country follows its refuel as an entered cost does.
func TestAttachRefuelCountries(t *testing.T) {
	refuels := []Refuel{refuelAtMinute(0, 5, 60, 50), refuelAtMinute(500, 505, 560, 40), refuelAtMinute(900, 905, 960, 40)}
	at := func(detected, after, before int) RefuelCountry {
		return RefuelCountry{RefuelDetectedAt: m(detected), WindowAfter: m(after), WindowBefore: m(before), Country: "SE"}
	}
	if got := AttachRefuelCountries(refuels, []RefuelCountry{at(960, 0, 1), at(40, 0, 40), at(800, 700, 800)}); !slices.Equal(got, []int{1, -1, 0}) {
		t.Errorf("attached %v", got)
	}
}
