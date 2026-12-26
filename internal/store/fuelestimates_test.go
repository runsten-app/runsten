package store

import (
	"context"
	"testing"

	"runsten/internal/core"
)

func TestFuelEstimates(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "other", "YV1AAAAAAAAAAAAA2")
	check := func(want, others core.FuelEstimates, wanted bool) {
		t.Helper()
		for acc, want := range map[string]core.FuelEstimates{a: want, b: others} {
			if got, err := s.FuelEstimates(ctx, acc); err != nil || got != want {
				t.Errorf("%+v, %v, want %+v", got, err, want)
			}
		}
		if got, err := s.FuelPricesWanted(ctx); err != nil || got != wanted {
			t.Errorf("wanted %v, %v, want %v", got, err, wanted)
		}
	}
	set := func(acc string, e core.FuelEstimates) {
		t.Helper()
		if err := s.SetFuelEstimates(ctx, acc, e); err != nil {
			t.Fatal(err)
		}
	}
	off, sweden, anywhere := core.FuelEstimates{}, core.FuelEstimates{On: true, Country: "SE"}, core.FuelEstimates{On: true}
	check(off, off, false)
	set(a, sweden)
	check(sweden, off, true)
	set(a, anywhere)
	set(b, sweden)
	check(anywhere, sweden, true)
	set(b, off)
	check(anywhere, off, true)
	set(a, off)
	set(a, off)
	check(off, off, false)
	if err := s.SetFuelEstimates(ctx, a, core.FuelEstimates{On: true, Country: "Sweden"}); err == nil {
		t.Error("a country that is no code stored")
	}
}
