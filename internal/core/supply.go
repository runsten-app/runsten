package core

import (
	"math"
	"slices"
	"time"
)

// Supply stores the attributed parts of one session. Household meter traces stay local.
type Supply struct {
	Method                   string
	StorageOrOtherGeneration bool
	Intervals                []SupplyInterval
	Valuation                *SourceValue
}

// SourceValue is the integration's own valuation, independent of the local tariff.
type SourceValue struct {
	Currency string
	Minor    int64
}

// SupplyInterval is an aligned, half-open window. Missing energy stays unattributed.
type SupplyInterval struct {
	Start, End  time.Time
	Grid, Solar float64
}

// ValidFor rejects double counting and intervals outside the measured session.
func (s Supply) ValidFor(m ChargingMeasurement) bool {
	if s.Valuation != nil {
		if _, ok := CurrencyOf(s.Valuation.Currency); !ok {
			return false
		}
	}
	prev := m.Start
	var sum float64
	for _, i := range s.Intervals {
		if i.Start.Before(prev) || !i.Start.Before(i.End) || i.End.After(m.End) || i.Grid < 0 || i.Solar < 0 {
			return false
		}
		sum += i.Grid + i.Solar
		prev = i.End
	}
	return sum <= m.KWh+1e-8
}

// Equal kWh can conceal different time-of-use prices or a different source valuation.
func sameSupply(a, b *Supply) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Method != b.Method || a.StorageOrOtherGeneration != b.StorageOrOtherGeneration {
		return false
	}
	if (a.Valuation == nil) != (b.Valuation == nil) || a.Valuation != nil && *a.Valuation != *b.Valuation {
		return false
	}
	return slices.EqualFunc(a.Intervals, b.Intervals, func(x, y SupplyInterval) bool {
		return x.Start.Equal(y.Start) && x.End.Equal(y.End) && x.Grid == y.Grid && x.Solar == y.Solar
	})
}

// SupplyTotals counts only sessions with attribution data. Financial totals are
// available only when all included sessions could be valued on the same basis.
type SupplyTotals struct {
	Sessions                int
	Grid, Solar, Unknown    float64
	Spend, Forgone, Savings Value[int64]
}

// SupplyBalance never treats a gap as grid energy. Even a late session on
// another charger can invalidate a previously unambiguous attribution.
func (m ChargingMeasurement) SupplyBalance() SupplyTotals {
	if m.Supply == nil {
		return SupplyTotals{}
	}
	b := SupplyTotals{Sessions: 1, Unknown: m.KWh}
	if m.Overlap || m.Supply.StorageOrOtherGeneration || !m.Supply.ValidFor(m) {
		return b
	}
	for _, i := range m.Supply.Intervals {
		b.Grid += i.Grid
		b.Solar += i.Solar
	}
	b.Unknown = math.Max(0, m.KWh-b.Grid-b.Solar)
	if b.Unknown < 1e-8 {
		b.Unknown = 0
	}
	return b
}

// ValueSupply compares identical intervals. If a window straddles a price
// change, its total alone cannot say how much was bought at either price.
func (m ChargingMeasurement) ValueSupply(p Place, c Currency) SupplyTotals {
	b := m.SupplyBalance()
	if b.Sessions == 0 || b.Unknown > 0 || m.Overlap || m.Supply.StorageOrOtherGeneration || m.KWh <= 0 {
		return b
	}
	var grid, export, baseline float64
	canExport := true
	for _, i := range m.Supply.Intervals {
		if i.Grid+i.Solar == 0 {
			continue
		}
		segs := p.Prices().Segments(i.Start, i.End)
		if len(segs) != 1 || !covers(segs, i.Start, i.End) {
			return b
		}
		grid += segs[0].PricePerKWh * i.Grid
		baseline += segs[0].PricePerKWh * (i.Grid + i.Solar)
		if i.Solar > 0 {
			rate, ok := p.feedIn(i.Start, i.End)
			if !ok {
				canExport = false
			}
			export += rate * i.Solar
		}
	}
	minor := func(x float64) int64 { return int64(math.Round(x * math.Pow10(c.MinorDigits))) }
	b.Spend = known(minor(grid))
	if canExport {
		b.Forgone = known(minor(export))
		b.Savings = known(minor(baseline) - b.Spend.V - b.Forgone.V)
	}
	return b
}

func (p Place) feedIn(start, end time.Time) (float64, bool) {
	loc := p.Location
	if loc == nil {
		loc = time.UTC
	}
	var rate Value[float64]
	var latest Date
	for _, v := range p.Tariff {
		if v.ValidFrom.compare(dateOf(start, loc)) <= 0 && v.ValidFrom.compare(latest) > 0 {
			rate = v.FeedIn
			latest = v.ValidFrom
		}
	}
	for _, v := range p.Tariff {
		if v.ValidFrom.compare(dateOf(start, loc)) > 0 && v.ValidFrom.compare(dateOf(end.Add(-time.Nanosecond), loc)) <= 0 && v.FeedIn != rate {
			return 0, false
		}
	}
	return rate.V, rate.OK
}

func (b *SupplyTotals) add(x SupplyTotals) {
	if x.Sessions == 0 {
		return
	}
	if b.Sessions == 0 {
		*b = x
		return
	}
	b.Sessions += x.Sessions
	b.Grid += x.Grid
	b.Solar += x.Solar
	b.Unknown += x.Unknown
	plus := func(a, c Value[int64]) Value[int64] {
		if !a.OK || !c.OK {
			return Value[int64]{}
		}
		return known(a.V + c.V)
	}
	b.Spend = plus(b.Spend, x.Spend)
	b.Forgone = plus(b.Forgone, x.Forgone)
	b.Savings = plus(b.Savings, x.Savings)
}
