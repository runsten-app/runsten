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
	of, left := attach(len(refuels), len(entered),
		func(i, j int) bool { return refuels[i].DetectedAt.Equal(entered[j].RefuelDetectedAt) },
		func(i, j int) bool {
			w := refuels[i].Window()
			return w.After.Before(entered[j].WindowBefore) && entered[j].WindowAfter.Before(w.Before)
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

// RefuelStats sums the refuels of a period.
type RefuelStats struct {
	Count    int
	Litres   float64 // Refuel.LitresPaid
	Cost     CostSum
	Orphaned OrphanedCosts
}

// AddRefuels counts the refuels dated in [from, to) (Refuel.Dated) in the totals and in
// their interval, and apart the entered costs no refuel takes, by their window's start.
// costs[i] is what refuels[i] cost, unknown past its end.
func (s *Summary) AddRefuels(refuels []Refuel, costs []Value[RefuelCost], orphans []RefuelCost, from, to time.Time) {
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
			if !cost.OK {
				st.Cost.Unknown++
				return
			}
			st.Cost.Entered++
			st.Cost.Min += cost.V.AmountMinor
			st.Cost.Max += cost.V.AmountMinor
		})
	}
	for _, o := range orphans {
		add(o.WindowAfter, func(st *RefuelStats) {
			st.Orphaned.Count++
			st.Orphaned.AmountMinor += o.AmountMinor
		})
	}
}
