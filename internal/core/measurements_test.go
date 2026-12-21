package core

import (
	"reflect"
	"testing"
	"time"
)

func TestMeasurementWindows(t *testing.T) {
	c := fixture()
	pr := Pricing{Currency: eur, Places: []Place{flatPlace()}, Params: DefaultCostParams()}
	baseline := pr.ChargeCost(c, Value[EnteredCost]{})
	if !baseline.OK {
		t.Fatal("missing tariff")
	}
	m := ChargingMeasurement{PlaceID: "home", Start: c.Start.Before, End: c.End.After, KWh: 30, Coverage: "complete"}
	for _, tc := range []struct {
		name   string
		change func(*ChargingMeasurement)
		reason string
	}{
		{"inner boundaries", func(*ChargingMeasurement) {}, "matched"},
		{"outer boundaries", func(m *ChargingMeasurement) { m.Start = c.Start.After; m.End = c.End.Before }, "matched"},
		{"touching", func(m *ChargingMeasurement) { m.Start = c.End.Before; m.End = m.Start.Add(time.Hour) }, ""},
		{"other vehicle", func(m *ChargingMeasurement) { m.VehicleID = "other" }, ""},
		{"other place", func(m *ChargingMeasurement) { m.PlaceID = "work" }, ""},
		{"unknown", func(m *ChargingMeasurement) { m.Coverage = "unknown" }, "incomplete"},
		{"early start", func(m *ChargingMeasurement) { m.Start = c.Start.After.Add(-time.Microsecond) }, "incomplete"},
		{"late start", func(m *ChargingMeasurement) { m.Start = m.Start.Add(time.Microsecond) }, "incomplete"},
		{"late end", func(m *ChargingMeasurement) { m.End = c.End.Before.Add(time.Microsecond) }, "incomplete"},
		{"early end", func(m *ChargingMeasurement) { m.End = m.End.Add(-time.Microsecond) }, "incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs := m
			tc.change(&obs)
			page := []Charge{c}
			MatchMeasurements(page, "car", pr.Places, []ChargingMeasurement{obs}, func(yield func(string, Charge) bool) { yield("car", c) })
			if got := page[0].Measurement; got.Reason != tc.reason || (got.Selected != nil) != (tc.reason == "matched") {
				t.Errorf("decision %+v", got)
			}
			got := pr.ChargeCost(page[0], Value[EnteredCost]{})
			if tc.reason == "matched" {
				if !got.OK || got.V.EnergyKWh != known(obs.KWh) || got.V.Efficiency.OK {
					t.Errorf("charger bill: %+v", got)
				}
			} else if !reflect.DeepEqual(got, baseline) {
				t.Errorf("changed bill: %+v", got)
			}
		})
	}
}

func TestMeasurementChoiceAcrossVehicles(t *testing.T) {
	c := fixture()
	places := []Place{flatPlace()}
	m := ChargingMeasurement{
		PlaceID: "home", Start: c.Start.Before, End: c.End.After, KWh: 21, Coverage: "complete",
		ChosenVehicle: "first", ChosenStart: c.Start.After, ChosenEnd: c.End.Before, ChosenPlace: "home",
	}
	match := func(id string) MeasurementMatch {
		page := []Charge{c}
		MatchMeasurements(page, id, places, []ChargingMeasurement{m}, func(yield func(string, Charge) bool) {
			yield("first", c)
			yield("second", c)
		})
		return page[0].Measurement
	}
	if got := match("first"); got.Selected == nil || got.Reason != "chosen" {
		t.Fatal(got)
	}
	if got := match("second"); got.Selected != nil || len(got.Options) != 0 {
		t.Fatal("session reused by another vehicle")
	}
	m.ChosenVehicle = ""
	for _, v := range []string{"first", "second"} {
		if got := match(v); got.Reason != "ambiguous" || got.Selected != nil || !got.Options[0].Selectable {
			t.Fatal(got)
		}
	}
}

func TestMeasurementPricing(t *testing.T) {
	pr := Pricing{Currency: eur, Places: []Place{homePlace()}, Params: DefaultCostParams()}
	for _, overnight := range []bool{false, true} {
		c := fixture()
		if overnight {
			c.End = Bounds{pt("2026-09-29 02:00"), pt("2026-09-29 02:10")}
		}
		m := ChargingMeasurement{PlaceID: "home", Start: c.Start.Before, End: c.End.After, KWh: 28, Coverage: "complete", Method: "counter_delta"}
		match := func(ms ...ChargingMeasurement) Charge {
			page := []Charge{c}
			MatchMeasurements(page, "car", pr.Places, ms, func(yield func(string, Charge) bool) { yield("car", c) })
			return page[0]
		}
		bill := func(c Charge) Value[Cost] { return pr.ChargeCost(c, Value[EnteredCost]{}) }
		baseline := bill(c)
		partial := m
		partial.Coverage = "partial"
		if !reflect.DeepEqual(bill(match(partial)), baseline) {
			t.Fatal("partial total changed the estimate")
		}
		c.EnergyGridKWh = val(32)
		other := m
		other.KWh = 33
		if !reflect.DeepEqual(bill(match(m, other)), bill(c)) {
			t.Fatal("conflict changed maker pricing")
		}
		m.ChosenVehicle, m.ChosenPlace, m.ChosenStart, m.ChosenEnd = "car", "home", c.Start.After, c.End.Before
		selected := match(m, other)
		expected := c
		expected.EnergyGridKWh = val(28)
		got := bill(selected)
		if !got.OK || got.V.Efficiency.OK || !reflect.DeepEqual(got, bill(expected)) {
			t.Fatalf("selected tariff: %+v", got)
		}
		price := pr.KWhPrice([]Charge{selected}, []Value[Cost]{got}, c.Start.After, c.End.Before)
		if !price.OK || price.V.EnergyKWh != 26.4 {
			t.Fatalf("driving denominator: %+v", price)
		}
		lines := []ReceiptLine{{Start: ReceiptTime{Time: m.Start}, BilledKWh: val(28), Currency: "EUR", GrossMinor: 830}}
		matches := MatchReceipts(pr, lines, []ReceiptCandidate{{VehicleID: "car", Charge: selected}}, nil, DefaultReceiptMatchParams())
		if len(matches) != 1 || matches[0].Status != ReceiptMatched || matches[0].Candidates[0].ExpectedGridEstimated || matches[0].Candidates[0].ExpectedGridKWh != val(28) {
			t.Fatalf("receipt: %+v", matches)
		}
		selected.PaidCost = known(Amount{Currency: "EUR", Minor: 840})
		if bill(selected).V.Min != 840 || pr.ChargeCost(selected, known(EnteredCost{AmountMinor: 815})).V.Min != 815 {
			t.Fatal("lost paid amount")
		}
		c.EnergyGridKWh = Value[float64]{}
		if !reflect.DeepEqual(bill(match()), baseline) {
			t.Fatal("withdrawal did not restore estimate")
		}
	}
}
