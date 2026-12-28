package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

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
	if k.Source == "other" {
		return ErrNotFound
	}
	if m.measurement.MeasurementKey == k {
		m.measurement = core.ChargingMeasurement{}
	}
	return nil
}

func TestMeasurementWrites(t *testing.T) {
	e, c := readerEnv(t)
	url := e.api.URL + "/api/v1/charging-measurements/ha/garage/session-42"
	body := `{"charger":"wallbox","place":"` + placeID(1) + `","vehicle":"` + car + `","started_at":"2026-09-28T18:30:00Z","ended_at":"2026-09-28T19:30:00Z","kwh":12,"resolution_kwh":0.01,"method":"counter_delta","coverage":"complete"}`
	period := `{"started_at":"2026-09-28T18:31:00Z","ended_at":"2026-09-28T19:29:00Z","kwh":12}`
	withPeriods := func(items string) string { return body[:len(body)-1] + `,"periods":[` + items + "]}" }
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
		{http.MethodPut, url, withPeriods(period), 204},
		{http.MethodPut, url, withPeriods(""), 400},
		{http.MethodPut, url, withPeriods(strings.Replace(period, "18:31", "18:29", 1)), 400},
		{http.MethodPut, url, withPeriods(strings.Replace(period, "19:29", "18:31", 1)), 400},
		{http.MethodPut, url, withPeriods(strings.Replace(period, "12", "11", 1)), 400},
		{http.MethodPut, url, withPeriods(strings.ReplaceAll(period+","+period, "12", "6")), 400},
		{http.MethodPut, url, strings.Replace(body, "19:30", "18:30", 1), 400},
		{http.MethodPut, url, strings.Replace(body, "counter_delta", "index", 1), 400},
		{http.MethodPut, url, strings.Replace(body, placeID(1), placeID(2), 1), 404},
		{http.MethodPut, url, strings.Replace(body, car, placeID(2), 1), 404},
		{http.MethodDelete, url + "!", "", 400},
		{http.MethodPut, url, strings.Replace(body, `"`+car+`"`, "null", 1), 204},
		{http.MethodPut, url, body, 204},
	} {
		r, b := withBearer(t, tc.method, tc.url, bearer, jsonType, tc.body)
		if tc.status == http.StatusNotFound {
			wantError(t, b, codeChargerRejected)
		}
		if r.status != tc.status {
			t.Errorf("%s %s: %d %s, want %d", tc.method, tc.body, r.status, b, tc.status)
		}
	}
	if m := e.reader.measurement; m.VehicleID != car || m.ExternalKey != "session-42" || m.KWh != 12 {
		t.Errorf("saved %+v", m)
	}
	supply := strings.TrimSuffix(body, "}") + `,"supply":{"method":"reported","storage_or_other_generation":false,"valuation":{"currency":"EUR","amount_minor":420},"intervals":[{"started_at":"2026-09-28T18:30:00Z","ended_at":"2026-09-28T19:30:00Z","grid_kwh":2,"solar_kwh":10}]}}`
	if r, b := withBearer(t, http.MethodPut, url, bearer, jsonType, supply); r.status != 204 || e.reader.measurement.Supply == nil || e.reader.measurement.Supply.Valuation.Minor != 420 {
		t.Fatal(r.status, b)
	}
	if r, _ := withBearer(t, http.MethodPut, url, bearer, jsonType, strings.Replace(supply, "solar_kwh\":10", "solar_kwh\":11", 1)); r.status != 400 {
		t.Fatal(r.status)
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
	var cost struct {
		Min        int64   `json:"min_minor"`
		Max        int64   `json:"max_minor"`
		Energy     float64 `json:"energy_kwh"`
		Efficiency *float64
	}
	if err := json.Unmarshal(after["cost"], &cost); err != nil || cost.Energy != 28 || cost.Efficiency != nil || cost.Min == 0 || cost.Min >= cost.Max {
		t.Fatalf("tariff: %s", after["cost"])
	}
	base := e.api.URL + "/api/v1/vehicles/" + car
	_, list := get(t, noFollow(), base+"/charges", c)
	if !strings.Contains(list, string(after["cost"])) {
		t.Fatalf("list cost differs: %s", list)
	}
	_, csv := get(t, noFollow(), base+"/charges.csv", c)
	if !strings.Contains(csv, ",tariff,28,,") {
		t.Fatalf("csv: %s", csv)
	}
	st := readStatement(t, e, c, statementDay)
	if st.EnergyKWh != 28 || len(st.Charges) != 1 || st.Charges[0].Source == nil || *st.Charges[0].Source != "charger" || st.Charges[0].Efficiency != nil {
		t.Fatalf("statement: %+v", st)
	}
	e.clk.Advance(18 * time.Hour)
	_, totals := get(t, noFollow(), base+"/stats", c)
	var report stats
	if err := json.Unmarshal([]byte(totals), &report); err != nil || report.Totals.Charges.Cost.MinMinor != cost.Min || report.Totals.Charges.Cost.MaxMinor != cost.Max {
		t.Fatalf("stats cost: %+v", report.Totals.Charges.Cost)
	}

	for _, key := range []string{"energy_grid_kwh", "energy_measured_kwh"} {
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

func (m *memReader) EditMeasurement(_ context.Context, _, _ string, _ EventRef, b MeasurementEdit) error {
	if b.Action == "save" {
		m.measurement.KWh = *b.KWh
		return nil
	}
	return ErrNotFound
}

func (m *memReader) MeasurementSources(context.Context, string, time.Time) ([]MeasurementSource, error) {
	return m.measurementPaths, nil
}

func TestMeasurementSourcesReadOnly(t *testing.T) {
	e, c := readerEnv(t)
	first := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	e.reader.measurementPaths = []MeasurementSource{{
		Place: "Home", PlaceID: placeID(1), Number: 1, Charger: "Wallbox", Via: "evcc",
		FirstObservedAt: first, End: first.Add(time.Hour), Coverage: "complete",
	}}
	url := e.api.URL + "/api/v1/charging-measurements/sources"
	r, b := withBearer(t, http.MethodGet, url, tokenWith(t, e, c), "", "")
	if r.status != http.StatusOK || !strings.Contains(b, `"first_observed_at":"2026-09-01T10:00:00Z"`) {
		t.Fatalf("sources %d %s", r.status, b)
	}
}

func (m *memReader) UnassignedMeasurements(_ context.Context, _ string, _ time.Time, _ string) ([]UnassignedMeasurement, string, error) {
	return []UnassignedMeasurement{{Reading: m.measurement}}, "", nil
}

func TestDriverMeasurements(t *testing.T) {
	e, c := readerEnv(t)
	url := e.api.URL + "/api/v1/vehicles/" + car + "/charges/2026-09-28T18:30:00.000000Z/measurements"
	const window = `"started_after":"2026-09-28T18:20:00Z","ended_before":"2026-09-28T21:56:00Z","place":""`
	save := `{"action":"save","id":"","kwh":12.3,"resolution_kwh":0.1,` + window + `}`
	for _, tc := range []struct {
		body, media string
		want        int
	}{
		{save, "text/plain", 415},
		{save, jsonType, 204},
		{strings.Replace(save, "12.3", "-1", 1), jsonType, 400},
		{`{"action":"choose","kwh":null,"resolution_kwh":null,` + window + `}`, jsonType, 400},
		{`{"action":"choose","kwh":null,"resolution_kwh":null,"id":"` + car + `",` + window + `}`, jsonType, 404},
	} {
		r, b := do(t, noFollow(), http.MethodPost, url, tc.media, tc.body, c)
		if r.status != tc.want {
			t.Errorf("%d: %s", r.status, b)
		}
	}
	if e.reader.measurement.KWh != 12.3 {
		t.Fatal("missing total")
	}
	if r, _ := withBearer(t, http.MethodPost, url, tokenWith(t, e, c, "measurements:write"), jsonType, save); r.status != 403 {
		t.Fatalf("writer: %d", r.status)
	}
	e.reader.measurement = core.ChargingMeasurement{ID: car, Method: "manual", Coverage: "complete", KWh: 12.3, ResolutionKWh: 0.1, Start: e.reader.charges[car][0].Start.After, End: e.reader.charges[car][0].End.Before}
	sources := e.api.URL + "/api/v1/charging-measurements/sources"
	if r, b := get(t, noFollow(), sources, c); r.status != 200 || !strings.Contains(b, `"items":[]`) {
		t.Errorf("sources %d %s", r.status, b)
	}
	list := e.api.URL + "/api/v1/charging-measurements/unassigned"
	if r, b := get(t, noFollow(), list, c); r.status != 200 || !strings.Contains(b, "12.3") {
		t.Errorf("list %d %s", r.status, b)
	}
	if r, _ := get(t, noFollow(), list+"?cursor=bad", c); r.status != 400 {
		t.Errorf("bad cursor: %d", r.status)
	}
}

func (*memReader) Installations(context.Context, string) ([]ChargerInstallation, error) {
	return []ChargerInstallation{}, nil
}

func (*memReader) ChangeInstallation(_ context.Context, _ string, b InstallationChange) (string, error) {
	if b.Place != placeID(1) {
		return "", ErrNotFound
	}
	return "setup", nil
}

func (*memReader) PairInstallation(_ context.Context, _, writer, source, _, _, _ string) error {
	if writer == "" || source != "ha" {
		return ErrNotFound
	}
	return nil
}

func TestInstallations(t *testing.T) {
	e, c := readerEnv(t)
	url := e.api.URL + "/api/v1/charger-installations"
	bearer := tokenWith(t, e, c, "measurements:write")
	post := `{"action":"create","name":"Garage","source":"ha","place":"` + placeID(1) + `"}`
	pair := `{"place":"` + placeID(1) + `","secret":"` + strings.Repeat("a", 64) + `"}`
	path := url + "/ha/" + placeID(2)
	for _, tc := range []struct {
		method, url, mime, data string
		want                    int
	}{
		{"GET", url, "", "", 200},
		{"POST", url, jsonType, post, 200},
		{"POST", url, jsonType, "{}", 400},
		{"POST", url, jsonType, strings.Replace(post, placeID(1), placeID(2), 1), 404},
		{"POST", url, "text/plain", post, 415},
		{"PUT", path, jsonType, pair, 403},
	} {
		if r, b := do(t, noFollow(), tc.method, tc.url, tc.mime, tc.data, c); r.status != tc.want {
			t.Error(tc, r.status, b)
		}
	}
	for _, tc := range []struct {
		method, url, mime, data string
		want                    int
	}{
		{"GET", url, "", "", 403},
		{"POST", url, jsonType, post, 403},
		{"PUT", path, jsonType, pair, 204},
		{"PUT", path, jsonType, "{}", 400},
		{"PUT", strings.Replace(path, "/ha/", "/other/", 1), jsonType, pair, 404},
		{"PUT", path, "text/plain", pair, 415},
		{"DELETE", e.api.URL + "/api/v1/charging-measurements/other/x/y", "", "", 404},
	} {
		r, b := withBearer(t, tc.method, tc.url, bearer, tc.mime, tc.data)
		if tc.method == http.MethodPut && tc.want == http.StatusNotFound {
			wantError(t, b, codeChargerRejected)
		}
		if r.status != tc.want {
			t.Error(tc, r.status, b)
		}
	}
}

func (m *memReader) PutChargerPower(_ context.Context, _, _ string, _ time.Time, p PowerReport) error {
	if m.power == nil || p.At.After(m.power.At) {
		m.power = &p.ChargerPower
	}
	return nil
}

func (m *memReader) ChargerPower(context.Context, string, string, string, time.Time) (*ChargerPower, error) {
	return m.power, nil
}

func TestLiveChargerPower(t *testing.T) {
	e, c := readerEnv(t)
	e.clk.Advance(h(23, 15).Sub(e.clk.Now()))
	e.reader.open = map[string]core.ChargeInProgress{car: openCharge()}
	url := e.api.URL + "/api/v1/charger-installations/ha/" + placeID(2) + "/power"
	token := tokenWith(t, e, c, "measurements:write")
	if r, _ := withBearer(t, http.MethodPut, url, token, "text/plain", "{}"); r.status != 415 {
		t.Fatal(r.status)
	}
	body := `{"vehicle":"` + car + `","sampled_at":"2026-09-28T23:14:00Z","power_w":7300}`
	for _, tc := range []struct {
		bearer, payload string
		want            int
	}{
		{tokenWith(t, e, c, "charges:place"), body, 403},
		{token, strings.Replace(body, "23:14", "23:16", 1), 400},
		{token, strings.Replace(body, "23:14", "23:13", 1), 400},
		{token, strings.Replace(body, "7300", "-1", 1), 400},
		{token, body[:len(body)-1] + `,"supply":{"sampled_at":"2026-09-28T23:14:00Z","solar_w":7301}}`, 400},
		{token, body[:len(body)-1] + `,"supply":{"sampled_at":"2026-09-28T23:13:49Z","solar_w":4200}}`, 400},
		{token, strings.Replace(body, "23:14:00", "23:13:59", 1), 204},
		{token, body[:len(body)-1] + `,"supply":{"sampled_at":"2026-09-28T23:13:57Z","solar_w":4200}}`, 204},
	} {
		if r, b := withBearer(t, http.MethodPut, url, tc.bearer, jsonType, tc.payload); r.status != tc.want {
			t.Errorf("%d want %d: %s", r.status, tc.want, b)
		}
	}
	if r, b := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/charging", c); r.status != 200 || !strings.Contains(b, `"solar_w":4200`) || !strings.Contains(b, `"power_w":7300`) || !strings.Contains(b, `"power_w":7400`) {
		t.Fatal(r.status, b)
	}
	e.clk.Advance(28 * time.Second)
	if r, b := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/charging", c); r.status != 200 || !strings.Contains(b, `"supply":null`) || !strings.Contains(b, `"power_w":7300`) {
		t.Fatal(r.status, b)
	}
	e.server.Limits = &historyLimit{account: account, unread: []string{car}}
	if r, _ := withBearer(t, http.MethodPut, url, token, jsonType, body); r.status != 404 {
		t.Fatal(r.status)
	}
	e.server.Limits = nil
	delete(e.reader.open, car)
	if r, _ := withBearer(t, http.MethodPut, url, token, jsonType, body); r.status != 404 {
		t.Fatal(r.status)
	}
}
