package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"runsten/internal/core"
)

const statementDay = "&from=2026-09-28T00:00:00Z&to=2026-09-29T00:00:00Z"

func TestChargeStatementJSON(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/"
	// The evening charge at home, estimated: 26.4 kWh into the battery over 0.88. The
	// night charge has no position, at no place.
	resp, body := get(t, noFollow(), base+car+"/charge-statement?place="+placeID(1)+statementDay, c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "charge-statement.json", body)

	for _, q := range []string{
		"?place=" + placeID(1) + "&from=2026-09-29T00:00:00Z&to=2026-09-28T00:00:00Z",
		"?place=" + placeID(1) + "&from=2026-01-01T00:00:00Z&to=2026-04-05T00:00:00Z", // over 93 days
		"?place=" + placeID(1) + "&from=2026-09-28T00:00:00Z",
		"?place=home" + statementDay,
		"?from=2026-09-28T00:00:00Z&to=2026-09-29T00:00:00Z",
	} {
		resp, body := get(t, noFollow(), base+car+"/charge-statement"+q, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, resp.status, body)
		}
		wantError(t, body, "invalid_parameter")
	}
	for _, path := range []string{
		foreign + "/charge-statement?place=" + placeID(1) + statementDay,
		car + "/charge-statement?place=" + placeID(9) + statementDay,
	} {
		resp, body := get(t, noFollow(), base+path, c)
		if resp.status != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, resp.status, body)
		}
		wantError(t, body, "not_found")
	}
}

type statement struct {
	ReadingsUnavailable bool `json:"readings_unavailable"`
	From, To            time.Time
	Charges             []struct {
		ID         string
		EnergyKWh  *float64 `json:"energy_kwh"`
		Source     *string  `json:"energy_source"`
		Efficiency *float64
	}
	EnergyKWh     float64 `json:"energy_kwh"`
	EnergyUnknown int     `json:"energy_unknown"`
}

func readStatement(t *testing.T, e *env, c *http.Cookie, q string) statement {
	t.Helper()
	resp, body := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/charge-statement?place="+placeID(1)+q, c)
	if resp.status != http.StatusOK {
		t.Fatalf("%s: %d %s", q, resp.status, body)
	}
	var s statement
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestChargeStatementCharges: the place of each charge is the list's, a charge is in the
// period it started in, the maker's record is stated as such, and an unknown energy is
// counted apart from the total.
func TestChargeStatementCharges(t *testing.T) {
	e, c := readerEnv(t)
	// Home takes the charges without a position: the night one, 17.6 kWh, is there too.
	place := homePlace(t)
	place.WithoutPosition = true
	e.settings.places[account] = []core.Place{place}
	e.reader.charges[car][0].Measurement.Reason = "unavailable"
	if r, _ := get(t, noFollow(), e.api.URL+"/api/v1/vehicles/"+car+"/charge-statement?place="+placeID(1)+statementDay, c); r.status != 500 {
		t.Fatal(r.status)
	}
	e.reader.charges[car][0].Measurement.Reason = ""
	e.reader.charges[car][0].EnergyGridKWh = some(29.456)

	s := readStatement(t, e, c, statementDay)
	if len(s.Charges) != 2 || s.EnergyKWh != 49.46 || s.EnergyUnknown != 0 || s.ReadingsUnavailable {
		t.Fatalf("day: %+v", s)
	}
	night, evening := s.Charges[0], s.Charges[1]
	if *night.EnergyKWh != 20 || *night.Source != "estimate" || *night.Efficiency != 0.88 {
		t.Errorf("night, oldest first: %+v", night)
	}
	if *evening.EnergyKWh != 29.46 || *evening.Source != "maker" || evening.Efficiency != nil {
		t.Errorf("evening: %+v", evening)
	}

	// The night charge, never seen, lies within [01:00, 04:00]: it is dated by the reading
	// that revealed it, at 04:00. A period from 02:00 has it, one from 04:00 too, though
	// it ended then; one from 04:01 leaves it to the one before, and one that ends at
	// 04:00 to the one after.
	if s := readStatement(t, e, c, "&from=2026-09-28T02:00:00Z&to=2026-09-29T00:00:00Z"); len(s.Charges) != 2 {
		t.Errorf("from 02:00: %+v", s)
	}
	if s := readStatement(t, e, c, "&from=2026-09-28T04:00:00Z&to=2026-09-29T00:00:00Z"); len(s.Charges) != 2 {
		t.Errorf("from 04:00: %+v", s)
	}
	if s := readStatement(t, e, c, "&from=2026-09-28T04:01:00Z&to=2026-09-29T00:00:00Z"); len(s.Charges) != 1 {
		t.Errorf("from 04:01: %+v", s)
	}
	if s := readStatement(t, e, c, "&from=2026-09-27T00:00:00Z&to=2026-09-28T04:00:00Z"); len(s.Charges) != 0 {
		t.Errorf("to 04:00: %+v", s)
	}

	e.reader.charges[car][1].EnergySoCKWh = core.Value[float64]{}
	if s := readStatement(t, e, c, statementDay); s.EnergyKWh != 29.46 || s.EnergyUnknown != 1 || s.Charges[0].Source != nil {
		t.Errorf("unknown energy: %+v", s)
	}
}

// TestChargeStatementHistory: the charges before the account's history are not stated,
// and a period wholly before it is empty, from equal to to.
func TestChargeStatementHistory(t *testing.T) {
	for _, tc := range []struct {
		name    string
		history time.Time
		charges int
		from    time.Time // the response's; zero: equal to its to
	}{
		{"evening charge before the history", h(19, 0), 0, h(19, 0)},
		{"history from noon", h(12, 0), 1, h(12, 0)},
		{"period wholly before", h(24+12, 0), 0, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, c := readerEnv(t)
			e.server.Limits = &historyLimit{account: account, from: tc.history}
			s := readStatement(t, e, c, statementDay)
			from := tc.from
			if from.IsZero() {
				from = s.To
			}
			if len(s.Charges) != tc.charges || !s.From.Equal(from) {
				t.Errorf("%+v", s)
			}
		})
	}
}
