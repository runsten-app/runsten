package api

import (
	"time"

	"runsten/internal/core"
)

type supplyInput struct {
	Method                   string                `json:"method" enum:"reported,estimated" doc:"Reported by the charger or estimated locally on aligned intervals after household demand."`
	StorageOrOtherGeneration bool                  `json:"storage_or_other_generation" doc:"Keep all energy unattributed if storage or another generator could supply the charger."`
	Valuation                null[sourceValueJSON] `json:"valuation"`
	Intervals                []supplyIntervalJSON  `json:"intervals" maxItems:"288" nullable:"false" doc:"Ordered non-overlapping intervals. Omit gaps. Unallocated kWh remain unknown."`
}

type sourceValueJSON struct {
	Currency string `json:"currency" pattern:"^[A-Z]{3}$"`
	Minor    int64  `json:"amount_minor"`
}

type supplyIntervalJSON struct {
	Start time.Time `json:"started_at"`
	End   time.Time `json:"ended_at"`
	Grid  float64   `json:"grid_kwh" minimum:"0" maximum:"100000"`
	Solar float64   `json:"solar_kwh" minimum:"0" maximum:"100000"`
}

func (s supplyInput) observation() *core.Supply {
	out := &core.Supply{Method: s.Method, StorageOrOtherGeneration: s.StorageOrOtherGeneration}
	if v := s.Valuation.v; s.Valuation.ok {
		out.Valuation = &core.SourceValue{Currency: v.Currency, Minor: v.Minor}
	}
	for _, i := range s.Intervals {
		out.Intervals = append(out.Intervals, core.SupplyInterval{Start: i.Start.UTC().Truncate(time.Microsecond), End: i.End.UTC().Truncate(time.Microsecond), Grid: i.Grid, Solar: i.Solar})
	}
	return out
}

type supplyTotalsJSON struct {
	Sessions int     `json:"sessions" doc:"Selected sessions with supply data. Other sessions are outside these sums."`
	Grid     float64 `json:"grid_kwh"`
	Solar    float64 `json:"solar_kwh"`
	Unknown  float64 `json:"unknown_kwh"`
	Spend    *int64  `json:"grid_spend_minor" doc:"Grid purchases in account currency. Null for incomplete pricing or a cost override."`
	Forgone  *int64  `json:"forgone_minor" doc:"Feed-in income forgone in account currency."`
	Savings  *int64  `json:"savings_minor" doc:"All-grid price less grid spend and forgone income. May be negative."`
}
type supplyJSON struct {
	Method    string                `json:"method" enum:"reported,estimated"`
	Coverage  string                `json:"coverage" enum:"complete,partial,unknown"`
	Valuation null[sourceValueJSON] `json:"valuation"`
	Totals    supplyTotalsJSON      `json:"totals"`
}

func supplyTotalsOf(b core.SupplyTotals) supplyTotalsJSON {
	return supplyTotalsJSON{Sessions: b.Sessions, Grid: b.Grid, Solar: b.Solar, Unknown: b.Unknown, Spend: opt(b.Spend, same), Forgone: opt(b.Forgone, same), Savings: opt(b.Savings, same)}
}

func supplyOf(m *core.ChargingMeasurement, cost core.Value[core.Cost], showCosts bool) null[supplyJSON] {
	if m == nil || m.Supply == nil {
		return null[supplyJSON]{}
	}
	b := m.SupplyBalance()
	if cost.OK && cost.V.Supply.Sessions > 0 {
		b = cost.V.Supply
	}
	s := &supplyJSON{Method: m.Supply.Method, Coverage: "complete", Totals: supplyTotalsOf(b)}
	if b.Solar+b.Grid == 0 {
		s.Coverage = "unknown"
	} else if b.Unknown > 0 {
		s.Coverage = "partial"
	}
	if v := m.Supply.Valuation; showCosts && v != nil {
		s.Valuation = known(sourceValueJSON{Currency: v.Currency, Minor: v.Minor})
	}
	return known(*s)
}
