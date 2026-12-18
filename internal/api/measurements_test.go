package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"runsten/internal/auth"
	"runsten/internal/core"
)

func (m *memReader) PutMeasurement(_ context.Context, _ string, obs core.ChargingMeasurement) error {
	if obs.PlaceID != placeID(1) {
		return ErrNotFound
	}
	m.measurement = obs
	return nil
}

func (m *memReader) DeleteMeasurement(_ context.Context, _ string, k core.MeasurementKey) error {
	if m.measurement.MeasurementKey == k {
		m.measurement = core.ChargingMeasurement{}
	}
	return nil
}

func TestMeasurementWrites(t *testing.T) {
	e, c := readerEnv(t)
	url := e.api.URL + "/api/v1/charging-measurements/ha/garage/session-42"
	body := `{"charger":"wallbox","place":"` + placeID(1) + `","vehicle":"` + car + `","started_at":"2026-09-28T18:30:00Z","ended_at":"2026-09-28T19:30:00Z","kwh":12,"resolution_kwh":0.01,"method":"counter_delta","coverage":"complete"}`
	other := tokenWith(t, e, c, "charges:place")
	bearer := tokenWith(t, e, c, "measurements:write")
	if r, _ := withBearer(t, http.MethodPut, url, bearer, "text/plain", body); r.status != http.StatusUnsupportedMediaType {
		t.Errorf("wrong content type: %d", r.status)
	}
	secret, id := e.token(t, auth.ScopeMeasurements)
	if r, _ := do(t, noFollow(), http.MethodDelete, e.api.URL+"/api/v1/tokens/"+id, "", "", c); r.status != 204 {
		t.Fatalf("revoke: %d", r.status)
	}
	if r, _ := withBearer(t, http.MethodPut, url, "Bearer "+secret, jsonType, body); r.status != http.StatusUnauthorized {
		t.Errorf("revoked token: %d", r.status)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		if r, _ := withBearer(t, method, url, other, jsonType, body); r.status != http.StatusForbidden {
			t.Errorf("%s without scope: %d", method, r.status)
		}
	}
	for _, tc := range []struct {
		method, url, body string
		status            int
	}{
		{http.MethodPut, url, strings.Replace(body, "19:30", "18:30", 1), 400},
		{http.MethodPut, url, strings.Replace(body, "counter_delta", "index", 1), 400},
		{http.MethodPut, url, strings.Replace(body, placeID(1), placeID(2), 1), 404},
		{http.MethodPut, url, strings.Replace(body, car, placeID(2), 1), 404},
		{http.MethodDelete, url + "!", "", 400},
		{http.MethodPut, url, strings.Replace(body, `"`+car+`"`, "null", 1), 204},
		{http.MethodPut, url, body, 204},
	} {
		r, b := withBearer(t, tc.method, tc.url, bearer, jsonType, tc.body)
		if r.status != tc.status {
			t.Errorf("%s %s: %d %s, want %d", tc.method, tc.body, r.status, b, tc.status)
		}
	}
	if m := e.reader.measurement; m.VehicleID != car || m.ExternalKey != "session-42" || m.KWh != 12 {
		t.Errorf("saved %+v", m)
	}
	if r, _ := withBearer(t, http.MethodPost, e.api.URL+"/api/v1/places", bearer, jsonType, workBody); r.status != http.StatusForbidden {
		t.Errorf("unrelated write %d", r.status)
	}
	if r, b := withBearer(t, http.MethodDelete, url, bearer, "", ""); r.status != 204 || e.reader.measurement.ExternalKey != "" {
		t.Errorf("withdraw %d %s", r.status, b)
	}
}

func TestMeasurementBalance(t *testing.T) {
	e, c := readerEnv(t)
	ch := &e.reader.charges[car][0]
	ch.EnergyGridKWh = some(30.)
	ch.EnergyMeasuredKWh = some(24.)
	url := e.api.URL + "/api/v1/vehicles/" + car + "/charges/2026-09-28T18:30:00.000000Z"
	read := func() map[string]json.RawMessage {
		t.Helper()
		_, body := get(t, noFollow(), url, c)
		var out map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := read()
	ch.Measurement = core.MeasurementMatch{Reason: "matched", Selected: &core.ChargingMeasurement{
		MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "42"},
		Charger:        "wallbox", Start: ch.Start.Before, End: ch.End.Before, KWh: 28, ResolutionKWh: 0.01, Coverage: "complete", Method: "session",
	}}
	after := read()
	for _, key := range []string{"cost", "energy_grid_kwh", "energy_measured_kwh"} {
		if string(before[key]) != string(after[key]) || len(after[key]) == 0 {
			t.Errorf("%s: %s vs %s", key, before[key], after[key])
		}
	}
	var energy struct {
		Reason      string             `json:"measurement_reason"`
		Measurement measurementJSON    `json:"measurement"`
		Charger     chargerEnergyJSON  `json:"charger"`
		Losses      chargingLossesJSON `json:"losses"`
	}
	if err := json.Unmarshal(after["energy"], &energy); err != nil {
		t.Fatal(err)
	}
	if energy.Reason != "matched" || energy.Measurement.Key != "42" || energy.Charger.Source != "external" || energy.Charger.KWh != 28 || energy.Losses.KWh != 4 {
		t.Fatalf("balance: %+v", energy)
	}
}
