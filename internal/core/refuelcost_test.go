package core

import (
	"reflect"
	"testing"
	"time"
)

func refuelAtMinute(after, before, detected int, litres float64) Refuel {
	return Refuel{DetectedAt: m(detected), Filled: Bounds{m(after), m(before)}, LevelBeforeL: 10, LevelAfterL: 10 + litres}
}

func paid(detected, after, before int, minor int64) RefuelCost {
	return RefuelCost{RefuelDetectedAt: m(detected), WindowAfter: m(after), WindowBefore: m(before), AmountMinor: minor}
}

// A cost follows its refuel through a rebuild that moves it, and is never attached by guess.
func TestAttachRefuelCosts(t *testing.T) {
	first, second := refuelAtMinute(0, 5, 60, 50), refuelAtMinute(500, 505, 560, 40)
	tests := []struct {
		name     string
		entered  []RefuelCost
		attached []Value[RefuelCost]
		orphans  []RefuelCost
	}{
		{"none", nil, make([]Value[RefuelCost], 2), nil},
		{"by detection", []RefuelCost{paid(560, 0, 1, 7)}, []Value[RefuelCost]{{}, known(paid(560, 0, 1, 7))}, nil},
		{"detected later since", []RefuelCost{paid(40, 0, 40, 7)}, []Value[RefuelCost]{known(paid(40, 0, 40, 7)), {}}, nil},
		// Refuels that touch by an end share no time.
		{"next to a window", []RefuelCost{paid(490, 60, 500, 7)}, make([]Value[RefuelCost], 2), []RefuelCost{paid(490, 60, 500, 7)}},
		{"across both", []RefuelCost{paid(300, 30, 520, 7)}, make([]Value[RefuelCost], 2), []RefuelCost{paid(300, 30, 520, 7)}},
		{
			"two for one",
			[]RefuelCost{paid(40, 0, 40, 7), paid(50, 0, 50, 8)},
			make([]Value[RefuelCost], 2),
			[]RefuelCost{paid(40, 0, 40, 7), paid(50, 0, 50, 8)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attached, orphans := AttachRefuelCosts([]Refuel{first, second}, tt.entered)
			if !reflect.DeepEqual(attached, tt.attached) || !reflect.DeepEqual(orphans, tt.orphans) {
				t.Errorf("attached %+v\norphans %+v", attached, orphans)
			}
		})
	}
}

func TestSummaryAddRefuels(t *testing.T) {
	day := func(n int) time.Time { return t0.Truncate(24*time.Hour).AddDate(0, 0, n) }
	at := func(n int, litres float64) Refuel {
		return Refuel{DetectedAt: day(n).Add(12 * time.Hour), Filled: Bounds{day(n).Add(-time.Hour), day(n)}, LevelAfterL: litres}
	}
	// Dated by Filled.Before: the first at the period's start, the last at its end, out.
	refuels := []Refuel{at(0, 50), at(1, 40), at(1, 30), at(2, 20), at(1, 10)}
	// The first has an entered cost, which its estimate never replaces.
	estimates := []Value[RefuelEstimate]{known(RefuelEstimate{AmountMinor: 1}), {}, known(RefuelEstimate{AmountMinor: 250}), known(RefuelEstimate{AmountMinor: 4})}
	costs := []Value[RefuelCost]{known(RefuelCost{AmountMinor: 1000, Litres: val(48.5)}), known(RefuelCost{AmountMinor: 500})}
	orphans := []RefuelCost{{WindowAfter: day(1), AmountMinor: 70}, {WindowAfter: day(3), AmountMinor: 9}}
	s := Summary{Buckets: []BucketStats{{Start: day(0), End: day(1)}, {Start: day(1), End: day(2)}}}
	s.AddRefuels(refuels, costs, estimates, orphans, day(0), day(2))
	first := RefuelStats{Count: 1, Litres: 48.5, Cost: CostSum{Min: 1000, Max: 1000, Entered: 1}}
	second := RefuelStats{Count: 3, Litres: 80, Cost: CostSum{Min: 750, Max: 750, Entered: 1, Unknown: 1}, Estimated: EstimatedCosts{1, 250}, Orphaned: OrphanedCosts{Count: 1, AmountMinor: 70}}
	total := RefuelStats{Count: 4, Litres: 128.5, Cost: CostSum{Min: 1750, Max: 1750, Entered: 2, Unknown: 1}, Estimated: second.Estimated, Orphaned: second.Orphaned}
	if s.Totals.Refuels != total || s.Buckets[0].Refuels != first || s.Buckets[1].Refuels != second {
		t.Errorf("totals %+v\nbuckets %+v", s.Totals.Refuels, s.Buckets)
	}
	var whole Summary // without a split
	whole.AddRefuels(refuels, costs, estimates, orphans, day(0), day(2))
	if whole.Totals.Refuels != total {
		t.Errorf("without a split: %+v", whole.Totals.Refuels)
	}
}
