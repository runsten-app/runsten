package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runsten/internal/core"
)

// memMeters keeps the readings of the places' meters in memory, the places being
// settings'.
type memMeters struct {
	mu       sync.Mutex
	settings *memSettings
	readings map[string][]core.MeterReading // by place
	next     int
	err      error
}

func (m *memMeters) hasPlace(ctx context.Context, acc, place string) bool {
	_, ok, _ := m.settings.Place(ctx, acc, place)
	return ok
}

func (m *memMeters) MeterReadings(ctx context.Context, acc, place string) ([]core.MeterReading, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	if !m.hasPlace(ctx, acc, place) {
		return nil, nil
	}
	return slices.Clone(m.readings[place]), nil
}

func (m *memMeters) AddMeterReading(ctx context.Context, acc, place string, r core.MeterReading) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.err != nil:
		return "", m.err
	case !m.hasPlace(ctx, acc, place):
		return "", ErrNotFound
	case slices.ContainsFunc(m.readings[place], func(x core.MeterReading) bool { return x.At.Equal(r.At) }):
		return "", ErrMeterReadingTaken
	case len(m.readings[place]) >= MaxMeterReadings:
		return "", ErrTooManyMeterReadings
	}
	if m.readings == nil {
		m.readings = map[string][]core.MeterReading{}
	}
	m.next++
	r.ID = fmt.Sprintf("7e1e0000-0000-4000-8000-%012d", m.next)
	m.readings[place] = append(m.readings[place], r)
	slices.SortFunc(m.readings[place], func(a, b core.MeterReading) int { return a.At.Compare(b.At) })
	return r.ID, nil
}

func (m *memMeters) DeleteMeterReading(ctx context.Context, acc, place, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	i := slices.IndexFunc(m.readings[place], func(x core.MeterReading) bool { return x.ID == id })
	if !m.hasPlace(ctx, acc, place) || i < 0 {
		return ErrNotFound
	}
	m.readings[place] = slices.Delete(m.readings[place], i, i+1)
	return nil
}

func addReading(t *testing.T, e *env, c *http.Cookie, place, body string) (reply, string) {
	t.Helper()
	return do(t, noFollow(), http.MethodPost, e.api.URL+apiPrefix+"/places/"+place+"/meter-readings", jsonType, body, c)
}

func TestMeterReadings(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + apiPrefix + "/places/" + placeID(1) + "/meter-readings"

	resp, body := get(t, noFollow(), base, c)
	if resp.status != http.StatusOK || strings.TrimSpace(body) != `{"items":[]}` {
		t.Fatalf("none: %d %s", resp.status, body)
	}
	// Kept to the second and to the thousandth.
	resp, body = addReading(t, e, c, strings.ToUpper(placeID(1)), `{"read_at":"2026-10-01T09:30:15.7+02:00","index_kwh":1234.56789}`)
	if resp.status != http.StatusCreated {
		t.Fatalf("add: %d %s", resp.status, body)
	}
	var r meterReadingJSON
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatal(err)
	}
	if !r.ReadAt.Equal(time.Date(2026, 10, 1, 7, 30, 15, 0, time.UTC)) || r.IndexKWh != 1234.568 || r.ID == "" {
		t.Errorf("added: %s", body)
	}
	if resp, body := addReading(t, e, c, placeID(1), `{"read_at":"2026-10-01T07:30:15Z","index_kwh":1}`); resp.status != http.StatusConflict {
		t.Errorf("same time: %d %s", resp.status, body)
	} else {
		wantError(t, body, codeReadingTaken)
	}
	for _, b := range []string{`{"read_at":"2026-10-01T07:30:15Z","index_kwh":-1}`, `{"index_kwh":1}`, `{"read_at":"2026-10-01T07:30:15Z","index_kwh":1000000000}`} {
		if resp, body := addReading(t, e, c, placeID(1), b); resp.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", b, resp.status, body)
		}
	}
	if resp, body := do(t, noFollow(), http.MethodPost, base, "text/plain", `{"read_at":"2026-10-01T07:30:15Z","index_kwh":1}`, c); resp.status != http.StatusUnsupportedMediaType {
		t.Errorf("not JSON: %d %s", resp.status, body)
	}
	for _, p := range []string{placeID(9), "home"} {
		if resp, body := addReading(t, e, c, p, `{"read_at":"2026-10-01T07:30:15Z","index_kwh":1}`); resp.status != http.StatusNotFound {
			t.Errorf("place %s: %d %s", p, resp.status, body)
		}
		if resp, body := get(t, noFollow(), e.api.URL+apiPrefix+"/places/"+p+"/meter-readings", c); resp.status != http.StatusNotFound {
			t.Errorf("list at %s: %d %s", p, resp.status, body)
		}
	}
	e.meters.readings[placeID(1)] = append(e.meters.readings[placeID(1)], make([]core.MeterReading, MaxMeterReadings)...)
	if resp, body := addReading(t, e, c, placeID(1), `{"read_at":"2026-11-01T07:30:15Z","index_kwh":1}`); resp.status != http.StatusConflict {
		t.Errorf("too many: %d %s", resp.status, body)
	} else {
		wantError(t, body, codeTooManyReadings)
	}
	e.meters.readings[placeID(1)] = e.meters.readings[placeID(1)][:1]

	resp, body = get(t, noFollow(), base, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"index_kwh":1234.568`) {
		t.Errorf("list: %d %s", resp.status, body)
	}
	places := e.api.URL + apiPrefix + "/places/"
	for _, u := range []string{
		base + "/" + placeID(7),                         // no such reading
		places + placeID(9) + "/meter-readings/" + r.ID, // another place
		places + "home/meter-readings/" + r.ID,          // not an ID
		base + "/latest",                                // nor here
	} {
		if resp, body := do(t, noFollow(), http.MethodDelete, u, "", "", c); resp.status != http.StatusNotFound {
			t.Errorf("delete %s: %d %s", u, resp.status, body)
		}
	}
	if resp, body := do(t, noFollow(), http.MethodDelete, base+"/"+r.ID, "", "", c); resp.status != http.StatusNoContent {
		t.Errorf("delete: %d %s", resp.status, body)
	}
	if resp, body := do(t, noFollow(), http.MethodDelete, base+"/"+r.ID, "", "", c); resp.status != http.StatusNotFound {
		t.Errorf("deleted twice: %d %s", resp.status, body)
	}
}

func TestMeterReadingsErrors(t *testing.T) {
	e, c := readerEnv(t)
	e.meters.err = errors.New("boom")
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "/places/" + placeID(1) + "/meter-readings", ""},
		{http.MethodPost, "/places/" + placeID(1) + "/meter-readings", `{"read_at":"2026-10-01T07:30:15Z","index_kwh":1}`},
		{http.MethodDelete, "/places/" + placeID(1) + "/meter-readings/" + placeID(2), ""},
		{http.MethodGet, "/vehicles/" + car + "/charge-statement?place=" + placeID(1) + statementDay, ""},
	} {
		contentType := ""
		if tt.body != "" {
			contentType = jsonType
		}
		resp, body := do(t, noFollow(), tt.method, e.api.URL+apiPrefix+tt.path, contentType, tt.body, c)
		if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
			t.Errorf("%s %s: %d %s", tt.method, tt.path, resp.status, body)
		}
	}
}

// TestChargeStatementMeter: the readings closest to the period's bounds give its energy,
// against the charges'.
func TestChargeStatementMeter(t *testing.T) {
	e, c := readerEnv(t)
	type meter struct {
		Start, End meterReadingJSON
		EnergyKWh  *float64 `json:"energy_kwh"`
		GapKWh     *float64 `json:"gap_kwh"`
	}
	read := func() *meter {
		t.Helper()
		resp, body := get(t, noFollow(), e.api.URL+apiPrefix+"/vehicles/"+car+"/charge-statement?place="+placeID(1)+statementDay, c)
		if resp.status != http.StatusOK {
			t.Fatalf("%d %s", resp.status, body)
		}
		var s struct{ Meter *meter }
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		return s.Meter
	}
	if m := read(); m != nil {
		t.Errorf("no reading: %+v", m)
	}
	// The day's charges at home: 30 kWh. The meter counted 32.5 between the readings.
	for _, b := range []string{
		`{"read_at":"2026-09-27T22:00:00Z","index_kwh":1000}`,
		`{"read_at":"2026-09-28T23:30:00Z","index_kwh":1032.5}`,
		`{"read_at":"2026-10-20T00:00:00Z","index_kwh":1500}`, // too far
	} {
		if resp, body := addReading(t, e, c, placeID(1), b); resp.status != http.StatusCreated {
			t.Fatalf("%d %s", resp.status, body)
		}
	}
	m := read()
	if m == nil || m.Start.IndexKWh != 1000 || m.End.IndexKWh != 1032.5 || *m.EnergyKWh != 32.5 || *m.GapKWh != 2.5 {
		t.Fatalf("meter: %+v", m)
	}
	e.reader.charges[car][0].Measurement.Reason = "unavailable"
	if m := read(); m == nil || m.EnergyKWh == nil || *m.EnergyKWh != 32.5 || m.GapKWh != nil {
		t.Fatalf("independent meter: %+v", m)
	}
	if s := readStatement(t, e, c, statementDay); !s.ReadingsUnavailable || s.EnergyUnknown != 1 || s.EnergyKWh != 0 {
		t.Fatalf("fallback counted: %+v", s)
	}
	e.reader.charges[car][0].Measurement.Reason = ""
	// A meter replaced: its index went back.
	e.meters.readings[placeID(1)][1].IndexKWh = 10
	if m := read(); m == nil || m.EnergyKWh != nil || m.GapKWh != nil {
		t.Errorf("index going back: %+v", m)
	}
	// An instance that keeps no readings states none, and has none to list.
	e.server.Meters = nil
	if m := read(); m != nil {
		t.Errorf("no meters: %+v", m)
	}
	if resp, body := get(t, noFollow(), e.api.URL+apiPrefix+"/places/"+placeID(1)+"/meter-readings", c); resp.status != http.StatusNotFound {
		t.Errorf("list without meters: %d %s", resp.status, body)
	}
	if resp, body := addReading(t, e, c, placeID(1), `{"read_at":"2026-12-01T00:00:00Z","index_kwh":1}`); resp.status != http.StatusNotFound {
		t.Errorf("add without meters: %d %s", resp.status, body)
	}
	if resp, body := do(t, noFollow(), http.MethodDelete, e.api.URL+apiPrefix+"/places/"+placeID(1)+"/meter-readings/"+placeID(2), "", "", c); resp.status != http.StatusNotFound {
		t.Errorf("delete without meters: %d %s", resp.status, body)
	}
}

// TestStatementMeterGap: the gap is the energy as it reads less the charges', never a
// hundredth off when the meter's thousandths round on a tie.
func TestStatementMeterGap(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	rs := []core.MeterReading{{At: from, IndexKWh: 100}, {At: to, IndexKWh: 100.005}}
	m := statementMeter(rs, from, to, 0.01)
	if !m.ok || m.v.EnergyKWh == nil || *m.v.EnergyKWh != 0.01 || *m.v.GapKWh != 0 {
		t.Fatalf("%+v", m)
	}
}
