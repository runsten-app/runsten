package core

import (
	"testing"
	"time"
)

func TestSupplyPricing(t *testing.T) {
	start := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	midnight := start.Add(time.Hour)
	end := midnight.Add(time.Hour)
	m := ChargingMeasurement{Start: start, End: end, KWh: 20, Supply: &Supply{Method: "reported", Intervals: []SupplyInterval{{start, midnight, 4, 6}, {midnight, end, 2, 8}}}}
	p := Place{Location: time.UTC, Tariff: []TariffVersion{
		{ValidFrom: Date{2026, 12, 1}, PricePerKWh: .25, FeedIn: known(.05)},
		{ValidFrom: Date{2027, 1, 1}, PricePerKWh: .40, FeedIn: known(.10)},
	}}
	eur, _ := CurrencyOf("EUR")
	b := m.ValueSupply(p, eur)
	if !m.Supply.ValidFor(m) || b.Grid != 6 || b.Solar != 14 || b.Unknown != 0 || b.Spend != known(int64(180)) || b.Forgone != known(int64(110)) || b.Savings != known(int64(360)) {
		t.Fatal(b)
	}
	p.Tariff[1].FeedIn = Value[float64]{}
	if b = m.ValueSupply(p, eur); b.Savings.OK || b.Forgone.OK || !b.Spend.OK {
		t.Fatal(b)
	}
	p.Tariff[1].FeedIn = known(0.)
	if b = m.ValueSupply(p, eur); b.Savings.V != 440 {
		t.Fatal(b)
	}
	m.Supply.Intervals = []SupplyInterval{{start, end, 6, 14}}
	if m.ValueSupply(p, eur).Spend.OK {
		t.Fatal("invented a split across midnight")
	}
	m.Supply.Intervals = []SupplyInterval{{start, midnight, 4, 6}}
	if b = m.ValueSupply(p, eur); b.Unknown != 10 || b.Spend.OK {
		t.Fatal(b)
	}
	m.Overlap = true
	if b = m.SupplyBalance(); b.Unknown != 20 || b.Grid+b.Solar != 0 {
		t.Fatal(b)
	}
	m.Overlap = false
	m.Supply.StorageOrOtherGeneration = true
	if b = m.SupplyBalance(); b.Unknown != 20 {
		t.Fatal(b)
	}
	m.Supply.Intervals = append(m.Supply.Intervals, SupplyInterval{start, end, 4, 2})
	if m.Supply.ValidFor(m) {
		t.Fatal("overlapping intervals")
	}
}

func TestSupplySummary(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, 0)
	p := Place{ID: "home", WithoutPosition: true, Location: time.UTC, Tariff: []TariffVersion{{ValidFrom: Date{2026, 1, 1}, PricePerKWh: .25, FeedIn: known(.05)}}}
	eur, _ := CurrencyOf("EUR")
	pr := Pricing{Currency: known(eur), Places: []Place{p}}
	var charges []Charge
	for _, d := range []time.Time{start.Add(time.Hour), end.Add(-time.Hour)} {
		m := &ChargingMeasurement{Start: d, End: d.Add(time.Hour), KWh: 20, Supply: &Supply{Method: "reported", Intervals: []SupplyInterval{{d, d.Add(time.Hour), 6, 14}}}}
		charges = append(charges, Charge{Start: Bounds{After: d, Before: d}, End: Bounds{After: m.End, Before: m.End}, DetectedAt: d, Measurement: MeasurementMatch{Selected: m}})
	}
	costs := pr.Costs(charges, nil)
	s, err := Summarize(nil, charges, costs, pr.Places, nil, nil, start, end, time.UTC, BucketMonth, ChargesAt{}, DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	b := s.Totals.Charges.Supply
	if b.Sessions != 2 || b.Solar != 28 || b.Spend.V != 300 || b.Savings.V != 560 || s.Buckets[0].Charges.Supply.Grid != 6 || s.Buckets[11].Charges.Supply.Grid != 6 {
		t.Fatal(b)
	}
	if c := pr.ChargeCost(charges[0], known(EnteredCost{AmountMinor: 999})); c.V.Min != 999 || c.V.Supply.Sessions != 0 {
		t.Fatal(c)
	}
	pr.Places[0].Tariff[0].PricePerKWh = .5
	if c := pr.ChargeCost(charges[0], Value[EnteredCost]{}); c.V.Min != 300 || c.V.Supply.Savings.V != 630 {
		t.Fatal(c)
	}
}
