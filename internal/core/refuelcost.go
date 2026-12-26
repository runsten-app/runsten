package core

import (
	"sort"
	"time"
)

// RefuelCost is what the user paid for a refuel. Like a charge's entered cost it is not
// derived: it names its refuel by DetectedAt, and keeps the refuel's window (Refuel.Window)
// at the time it was entered, to find the refuel again should a rebuild move DetectedAt.
type RefuelCost struct {
	RefuelDetectedAt          time.Time
	WindowAfter, WindowBefore time.Time
	AmountMinor               int64          // what was paid, in minor units; 0 is free
	Litres                    Value[float64] // from the receipt
	Note                      string
}

// Window is the interval that holds the refuel and the reading that revealed it.
func (r Refuel) Window() Bounds { return Bounds{After: r.Filled.After, Before: r.DetectedAt} }

// LitresPaid are the litres of a refuel: those of its receipt when entered, else the
// estimate of its levels.
func (r Refuel) LitresPaid(cost Value[RefuelCost]) float64 {
	if cost.OK && cost.V.Litres.OK {
		return cost.V.Litres.V
	}
	return r.Litres()
}

// AttachRefuelCosts finds the refuel of each entered cost, as AttachCosts a charge's:
// attached[i] is the entered cost of refuels[i].
func AttachRefuelCosts(refuels []Refuel, entered []RefuelCost) (attached []Value[RefuelCost], orphans []RefuelCost) {
	of, left := attachToRefuels(refuels, len(entered), func(j int) (time.Time, Bounds) {
		return entered[j].RefuelDetectedAt, Bounds{entered[j].WindowAfter, entered[j].WindowBefore}
	})
	attached = make([]Value[RefuelCost], len(refuels))
	for i, j := range of {
		if j >= 0 {
			attached[i] = known(entered[j])
		}
	}
	for _, j := range left {
		orphans = append(orphans, entered[j])
	}
	return attached, orphans
}

// attachToRefuels is attach for what was entered for refuels: detectedAt and window are
// those of its refuel when the j-th was entered.
func attachToRefuels(refuels []Refuel, entered int, of func(j int) (detectedAt time.Time, window Bounds)) (taken, orphans []int) {
	return attach(len(refuels), entered,
		func(i, j int) bool {
			at, _ := of(j)
			return refuels[i].DetectedAt.Equal(at)
		},
		func(i, j int) bool {
			w := refuels[i].Window()
			_, o := of(j)
			return w.After.Before(o.Before) && o.After.Before(w.Before)
		})
}

// RefuelStats sums the refuels of a period.
type RefuelStats struct {
	Count     int
	Litres    float64 // Refuel.LitresPaid
	Cost      CostSum // the entered costs and the estimates
	Estimated EstimatedCosts
	Orphaned  OrphanedCosts
}

// EstimatedCosts are the part of a CostSum that is estimated.
type EstimatedCosts struct {
	Count       int
	AmountMinor int64
}

// AddRefuels counts the refuels dated in [from, to) (Refuel.Dated) in the totals and in
// their interval, and apart the entered costs no refuel takes, by their window's start.
// costs[i] is what was entered for refuels[i], and estimates[i] what it cost by estimate,
// which only counts without it; both are unknown past their ends.
func (s *Summary) AddRefuels(refuels []Refuel, costs []Value[RefuelCost], estimates []Value[RefuelEstimate], orphans []RefuelCost, from, to time.Time) {
	add := func(t time.Time, f func(*RefuelStats)) {
		if !in(t, from, to) {
			return
		}
		f(&s.Totals.Refuels)
		if i := sort.Search(len(s.Buckets), func(i int) bool { return s.Buckets[i].End.After(t) }); i < len(s.Buckets) {
			f(&s.Buckets[i].Refuels)
		}
	}
	for i, r := range refuels {
		var cost Value[RefuelCost]
		if i < len(costs) {
			cost = costs[i]
		}
		add(r.Dated(), func(st *RefuelStats) {
			st.Count++
			st.Litres += r.LitresPaid(cost)
			amount := cost.V.AmountMinor
			switch {
			case cost.OK:
				st.Cost.Entered++
			case i < len(estimates) && estimates[i].OK:
				amount = estimates[i].V.AmountMinor
				st.Estimated.Count++
				st.Estimated.AmountMinor += amount
			default:
				st.Cost.Unknown++
			}
			st.Cost.Min += amount
			st.Cost.Max += amount
		})
	}
	for _, o := range orphans {
		add(o.WindowAfter, func(st *RefuelStats) {
			st.Orphaned.Count++
			st.Orphaned.AmountMinor += o.AmountMinor
		})
	}
}
