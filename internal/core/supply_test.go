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
	if c := pr.ChargeCost(charges[0], Value[EnteredCost]{}); c.V.Min != 300 || c.V.EnergyKWh != known(20.) || c.V.Supply.Savings.V != 630 {
		t.Fatal(c)
	}
}

func TestConflictingSupply(t *testing.T) {
	c := fixture()
	pr := Pricing{Currency: eur, Places: []Place{flatPlace()}, Params: DefaultCostParams()}
	a := ChargingMeasurement{PlaceID: "home", Start: c.Start.Before, End: c.End.After, KWh: 20, Coverage: "complete"}
	a.Supply = &Supply{Method: "reported", Intervals: []SupplyInterval{{a.Start, a.End, 6, 14}}}
	b := a
	b.Supply = &Supply{Method: "reported", Intervals: []SupplyInterval{{a.Start, a.End, 20, 0}}}
	match := func(x, y ChargingMeasurement) MeasurementMatch {
		return selectMeasurement(c, "car", "home", []ChargingMeasurement{x, y}, []ownership{{possible: 1, exact: 1}, {possible: 1, exact: 1}})
	}
	for _, pair := range [][2]ChargingMeasurement{{a, b}, {b, a}} {
		c.Measurement = match(pair[0], pair[1])
		if c.Measurement.Reason != "conflict" || c.Measurement.Selected != nil || pr.ChargeEnergy(c).ChargerKWh != known(20.) || pr.ChargeCost(c, Value[EnteredCost]{}).OK {
			t.Errorf("used a disputed split: %+v", c.Measurement)
		}
	}
	b.Supply = &Supply{Method: "reported", Intervals: []SupplyInterval{{a.Start, a.End, 6, 14}}}
	if match(a, b).Reason != "duplicate" {
		t.Fatal("identical splits")
	}
	b.Supply = nil
	if match(a, b).Reason != "conflict" || match(b, a).Reason != "conflict" {
		t.Fatal("missing split")
	}
	a.ChosenVehicle, a.ChosenPlace, a.ChosenStart, a.ChosenEnd = "car", "home", c.Start.After, c.End.Before
	if got := match(b, a); got.Reason != "chosen" || got.Selected.Supply == nil {
		t.Fatal(got)
	}
}

func TestReceiptSupply(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	m := &ChargingMeasurement{Start: start, End: end, KWh: 20, Supply: &Supply{Method: "reported", Intervals: []SupplyInterval{{start, end, 6, 14}}}}
	c := Charge{Start: Bounds{After: start, Before: start}, End: Bounds{After: end, Before: end}, DetectedAt: start, Measurement: MeasurementMatch{Selected: m}}
	match := func(kwh float64) ReceiptMatchStatus {
		lines := []ReceiptLine{{Row: 1, Start: ReceiptTime{Time: start}, Currency: "EUR", GrossMinor: 150, BilledKWh: known(kwh)}}
		return MatchReceipts(Pricing{Currency: eur}, lines, []ReceiptCandidate{{VehicleID: "car", Charge: c}}, nil, DefaultReceiptMatchParams())[0].Status
	}
	if match(6) != ReceiptMatched || match(20) != ReceiptUnmatched {
		t.Fatal("must compare grid purchases")
	}
	m.KWh = 19
	if m.SupplyBalance().Unknown != 19 || match(6) != ReceiptUnavailable {
		t.Fatal("stale split")
	}
	m.KWh = 21
	if match(6) != ReceiptUnavailable {
		t.Fatal("partial split")
	}
}
