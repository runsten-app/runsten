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
			if got := pr.ChargeCost(page[0], Value[EnteredCost]{}); !reflect.DeepEqual(got, baseline) {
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
