package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// SetVehicleIdleBeforeSleep writes the idle time like the store, without checking it.
func (m *memReader) SetVehicleIdleBeforeSleep(_ context.Context, acc, vehicle string, minutes int) error {
	m.writes++
	if m.modelErr != nil {
		return m.modelErr
	}
	for i, v := range m.vehicles[acc] {
		if v.ID == vehicle {
			m.vehicles[acc][i].IdleBeforeSleepMinutes = minutes
			return nil
		}
	}
	return ErrNotFound
}

func TestPutVehicleSleep(t *testing.T) {
	e, c := readerEnv(t)
	// car becomes a Tesla; chosen stays a Volvo to check the non-Tesla refusal.
	e.reader.vehicles[account][0].Provider = "tesla"
	e.reader.vehicles[account][0].VIN = teslaVIN
	u := e.api.URL + "/api/v1/vehicles/"
	put := func(vehicle, body string) (reply, string) {
		t.Helper()
		return do(t, noFollow(), http.MethodPut, u+vehicle+"/sleep", jsonType, body, c)
	}
	idle := func(body string) *int {
		t.Helper()
		var v struct {
			Idle *int `json:"idle_before_sleep_minutes"`
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v.Idle
	}
	str := func(p *int) string {
		if p == nil {
			return "<null>"
		}
		return strconv.Itoa(*p)
	}

	if _, body := get(t, noFollow(), u+car, c); idle(body) != nil {
		t.Errorf("a vehicle without a sleep setting: %s", str(idle(body)))
	}
	resp, body := put(car, `{"idle_before_sleep_minutes":10}`)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "vehicle-sleep.json", body)

	for _, tt := range []struct{ name, body, want string }{
		{"minimum", `{"idle_before_sleep_minutes":3}`, "3"},
		{"maximum", `{"idle_before_sleep_minutes":30}`, "30"},
		{"reset to default", `{"idle_before_sleep_minutes":null}`, "<null>"},
	} {
		resp, body := put(car, tt.body)
		if resp.status != http.StatusOK || str(idle(body)) != tt.want {
			t.Errorf("%s: %d %s", tt.name, resp.status, body)
		}
		// What was written shows on every read, the list's included.
		if _, read := get(t, noFollow(), u+car, c); str(idle(read)) != tt.want {
			t.Errorf("%s, read again: %s", tt.name, read)
		}
		if _, list := get(t, noFollow(), e.api.URL+"/api/v1/vehicles", c); tt.want != "<null>" && !strings.Contains(list, `"idle_before_sleep_minutes":`+tt.want) {
			t.Errorf("%s, in the list: %s", tt.name, list)
		}
	}

	// Tesla Fleet API vehicles accept the setting too, and PUT /model preserves it in the response.
	e.reader.vehicles[account][0].Provider = "tesla_fleet"
	if resp, body := put(car, `{"idle_before_sleep_minutes":12}`); resp.status != http.StatusOK || str(idle(body)) != "12" {
		t.Errorf("tesla_fleet: %d %s", resp.status, body)
	}
	if resp, body := do(t, noFollow(), http.MethodPut, u+car+"/model", jsonType, `{"variant_id":null,"ac_max_kw":null}`, c); resp.status != http.StatusOK || str(idle(body)) != "12" {
		t.Errorf("put model after sleep: %d %s", resp.status, body)
	}
	e.reader.vehicles[account][0].Provider = "tesla"

	writes := e.reader.writes
	// A non-Tesla vehicle has no sleep window.
	resp, body = put(chosen, `{"idle_before_sleep_minutes":10}`)
	if resp.status != http.StatusConflict {
		t.Errorf("volvo: %d %s", resp.status, body)
	}
	wantError(t, body, codeNotTesla)

	for _, tt := range []struct{ name, body string }{
		{"below min", `{"idle_before_sleep_minutes":2}`},
		{"zero", `{"idle_before_sleep_minutes":0}`},
		{"negative", `{"idle_before_sleep_minutes":-5}`},
		{"above max", `{"idle_before_sleep_minutes":31}`},
		{"not whole", `{"idle_before_sleep_minutes":5.5}`},
		{"not a number", `{"idle_before_sleep_minutes":"10"}`},
		{"a key missing", `{}`},
		{"an unknown key", `{"idle_before_sleep_minutes":null,"extra":1}`},
	} {
		resp, body := put(car, tt.body)
		if resp.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", tt.name, resp.status, body)
		}
		wantError(t, body, codeInvalidBody)
	}
	for _, id := range []string{foreign, "0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a09", "not-a-uuid"} {
		resp, body := put(id, `{"idle_before_sleep_minutes":10}`)
		if resp.status != http.StatusNotFound {
			t.Errorf("%s: %d", id, resp.status)
		}
		wantError(t, body, codeNotFound)
	}
	if e.reader.writes != writes {
		t.Errorf("%d refused writes reached the store", e.reader.writes-writes)
	}
	if v := e.reader.vehicles["other"][0]; v.IdleBeforeSleepMinutes != 0 {
		t.Errorf("another account's vehicle written: %+v", v)
	}

	// The vehicle gone between the read and the write.
	e.reader.modelErr = ErrNotFound
	if resp, body := put(car, `{"idle_before_sleep_minutes":10}`); resp.status != http.StatusNotFound {
		t.Errorf("gone: %d %s", resp.status, body)
	}
}

func TestVehicleSleepErrors(t *testing.T) {
	e, c := readerEnv(t)
	e.reader.vehicles[account][0].Provider = "tesla"
	u := e.api.URL + "/api/v1/vehicles/" + car + "/sleep"
	e.reader.modelErr = errors.New("boom")
	resp, body := do(t, noFollow(), http.MethodPut, u, jsonType, `{"idle_before_sleep_minutes":10}`, c)
	if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
		t.Errorf("write failed: %d %s", resp.status, body)
	}
	wantError(t, body, codeInternal)

	// Written, but the vehicle's details not read for the response.
	e.reader.modelErr = nil
	e.server.States = failingStates{}
	resp, body = do(t, noFollow(), http.MethodPut, u, jsonType, `{"idle_before_sleep_minutes":10}`, c)
	if resp.status != http.StatusInternalServerError {
		t.Errorf("details not read: %d %s", resp.status, body)
	}
	wantError(t, body, codeInternal)

	for _, contentType := range []string{"", "text/plain"} {
		resp, body := do(t, noFollow(), http.MethodPut, u, contentType, `{"idle_before_sleep_minutes":null}`, c)
		if resp.status != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: %d", contentType, resp.status)
		}
		wantError(t, body, codeUnsupportedMediaType)
	}
}
