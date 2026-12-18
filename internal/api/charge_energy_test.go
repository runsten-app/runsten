package api

import (
	"encoding/json"
	"testing"

	"runsten/internal/core"
)

func TestChargeEnergyJSON(t *testing.T) {
	e, cookie := readerEnv(t)
	ch := &e.reader.charges[car][0]
	ch.EnergyGridKWh, ch.EnergyMeasuredKWh = some(30.), some(24.)
	ch.ChargerWindowMatches = true
	_, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/charges/2026-09-28T18:30:00.000000Z", cookie)
	// A client using only the old fields still gets the original measurements.
	var legacy struct {
		Grid     float64 `json:"energy_grid_kwh"`
		Measured float64 `json:"energy_measured_kwh"`
	}
	if err := json.Unmarshal([]byte(body), &legacy); err != nil || legacy.Grid != 30 || legacy.Measured != 24 {
		t.Fatalf("legacy: %+v, %v", legacy, err)
	}
	var current struct {
		Energy struct {
			Battery batteryGainJSON    `json:"battery"`
			Charger chargerEnergyJSON  `json:"charger"`
			Losses  chargingLossesJSON `json:"losses"`
		} `json:"energy"`
	}
	if err := json.Unmarshal([]byte(body), &current); err != nil {
		t.Fatal(err)
	}
	got := current.Energy
	if got.Battery != (batteryGainJSON{KWh: 24, Source: "counter"}) ||
		got.Charger != (chargerEnergyJSON{KWh: 30, Source: "manufacturer"}) ||
		got.Losses != (chargingLossesJSON{KWh: 6, Pct: 20}) {
		t.Fatalf("energy: %+v", got)
	}
	ch.EnergyMeasuredKWh.OK = false
	ch.ChargerSoCMatches = true
	if balance := chargeEnergyOf(core.Pricing{Params: core.DefaultCostParams()}.ChargeEnergy(*ch)); !balance.Losses.ok || !balance.Losses.v.Estimated {
		t.Fatalf("expected estimated losses: %+v", balance)
	}
}
