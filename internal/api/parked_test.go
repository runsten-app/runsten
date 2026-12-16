package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"runsten/internal/core"
)

func TestParkedJSON(t *testing.T) {
	e, c := readerEnv(t)
	e.clk.Advance(18 * time.Hour) // 23:00 UTC, after the last event
	base := e.api.URL + "/api/v1/vehicles/"

	// Without from nor to: from the first event until now, the sleep states read.
	resp, body := get(t, noFollow(), base+car+"/parked", c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "parked.json", body)

	// The stops are those the statistics sum, over the same period.
	var p struct {
		Items []struct {
			TimeS      int64    `json:"time_s"`
			SoCLossPct *float64 `json:"soc_loss_pct"`
			AsleepS    int64    `json:"asleep_s"`
			From       string   `json:"from"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatal(err)
	}
	_, sb := get(t, noFollow(), base+car+"/stats", c)
	var s stats
	if err := json.Unmarshal([]byte(sb), &s); err != nil {
		t.Fatal(err)
	}
	var timeS, asleep int64
	var loss float64
	unknown := 0
	for i, it := range p.Items {
		timeS += it.TimeS
		asleep += it.AsleepS
		if it.SoCLossPct == nil {
			unknown++
		} else {
			loss += *it.SoCLossPct
		}
		if i > 0 && it.From > p.Items[i-1].From {
			t.Errorf("not newest first: %s after %s", it.From, p.Items[i-1].From)
		}
	}
	if sp := s.Totals.Parked; len(p.Items) == 0 || len(p.Items) != sp.Intervals || timeS != sp.TimeS ||
		loss != sp.SoCLossPct || unknown != sp.SoCLossUnknown || asleep != sp.AsleepS {
		t.Errorf("stops %d, %d s, %g %%, %d unknown, %d s asleep; stats %+v", len(p.Items), timeS, loss, unknown, asleep, sp)
	}

	// A reading of the climate running within the stops of 04:00 → 06:55 and 13:00 → 16:35,
	// further than an hour from their ends, leaves them out of the rate; one 10 minutes into
	// the stop of 07:40 does not (just after a drive). The stop of 13:00, whose loss is
	// unknown, was in no rate: the statistics count the other only.
	climate := func(at time.Time) core.Record {
		return core.Record{FetchedAt: at, CheckedAt: at, Snapshot: core.Snapshot{
			Covers: core.FieldClimate, Climate: core.Some(core.Climate{On: core.Some(true, at)}, at),
		}}
	}
	e.reader.climate[car] = []core.Record{climate(h(5, 30)), climate(h(14, 30)), climate(h(7, 50))}
	_, body = get(t, noFollow(), base+car+"/parked", c)
	var withClimate parkedJSON
	if err := json.Unmarshal([]byte(body), &withClimate); err != nil {
		t.Fatal(err)
	}
	var on []time.Time
	for _, it := range withClimate.Items {
		if it.ClimateOn {
			on = append(on, it.From)
			if it.Rated {
				t.Errorf("rated with the climate on: %+v", it)
			}
		}
	}
	if len(on) != 2 || !on[0].Equal(h(13, 0)) || !on[1].Equal(h(4, 0)) || withClimate.ClimateMarginS != 3600 {
		t.Errorf("climate on in %v, margin %d s", on, withClimate.ClimateMarginS)
	}
	_, sb = get(t, noFollow(), base+car+"/stats", c)
	var sc struct {
		Totals struct {
			Parked ParkedStatsFields `json:"parked"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(sb), &sc); err != nil {
		t.Fatal(err)
	}
	if p := sc.Totals.Parked; p.ClimateLeftOut != 1 || p.Intervals != s.Totals.Parked.Intervals || p.SoCLossPct != s.Totals.Parked.SoCLossPct {
		t.Errorf("stats with the climate on: %+v", p)
	}
	delete(e.reader.climate, car)

	// A period without an event, and a vehicle without any.
	for _, target := range []string{
		base + car + "/parked?from=2026-09-01T00:00:00Z&to=2026-09-15T00:00:00Z",
		base + parked + "/parked",
	} {
		resp, body := get(t, noFollow(), target, c)
		var empty parkedJSON
		if err := json.Unmarshal([]byte(body), &empty); resp.status != http.StatusOK || err != nil || len(empty.Items) != 0 {
			t.Errorf("%s: %d %s", target, resp.status, body)
		}
	}
	// Errors.
	resp, body = get(t, noFollow(), base+car+"/parked?from=2026-09-28T12:00:00Z&to=2026-09-28T12:00:00Z", c)
	if resp.status != http.StatusBadRequest {
		t.Errorf("from = to: %d %s", resp.status, body)
	}
	wantError(t, body, codeInvalidParameter)
	resp, body = get(t, noFollow(), base+"0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1aff/parked", c)
	if resp.status != http.StatusNotFound {
		t.Errorf("another vehicle: %d %s", resp.status, body)
	}
	// The event before the history the account sees opens no stop: neither its ID nor
	// its end is shown.
	e.server.Limits = &historyLimit{account: account, from: h(12, 0)}
	resp, body = get(t, noFollow(), base+car+"/parked", c)
	var limited parkedJSON
	if err := json.Unmarshal([]byte(body), &limited); resp.status != http.StatusOK || err != nil || len(limited.Items) == 0 {
		t.Fatalf("limited: %d %s", resp.status, body)
	}
	for _, it := range limited.Items {
		if it.From.Before(h(12, 0)) {
			t.Errorf("a stop after a hidden event: %+v", it)
		}
	}
	e.server.Limits = nil

	e.server.Readings = failingReadings{}
	defer func() { e.server.Readings = e.reader }()
	if resp, body := get(t, noFollow(), base+car+"/parked", c); resp.status != http.StatusInternalServerError {
		t.Errorf("sleep not read: %d %s", resp.status, body)
	}
}

// A charge-only export without odometers cannot establish a stop, even
// between its last charge and the first event Runsten saw.
func TestParkedChargeOnlyImport(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/" + car
	charge := func(hour int) core.Charge {
		return core.ChargeSession{
			Start: h(hour, 0), End: h(hour+1, 0), StartSoC: some(40.0), EndSoC: some(80.0),
		}.Imported("vw_data_act", fromAPI, h(0, 0))
	}
	e.reader.charges[car] = []core.Charge{charge(-24), charge(-48)}
	e.reader.trips[car] = []core.Trip{{
		DetectedAt: h(1, 0), Start: core.Bounds{After: h(0, 55), Before: h(1, 0)},
		End: core.Bounds{After: h(2, 0), Before: h(2, 5)}, StartSoC: some(50.0),
		StartOdometerKm: some(1200.0), OutsideTempC: some(10.0),
	}}
	var stops parkedJSON
	var summary stats
	for path, out := range map[string]any{"/parked": &stops, "/stats": &summary} {
		resp, body := get(t, noFollow(), base+path, c)
		if resp.status != http.StatusOK || json.Unmarshal([]byte(body), out) != nil {
			t.Fatalf("%s: %d %s", path, resp.status, body)
		}
	}
	if len(stops.Items) != 0 || summary.Totals.Parked.Intervals != 0 || summary.Totals.Charges.Count != 2 ||
		summary.Totals.Trips.Count != 1 || len(summary.ParkedByTemperature.Bands) != 0 || summary.ParkedByTemperature.LeftOut != 0 {
		t.Errorf("stops %+v, totals %+v, by temperature %+v", stops.Items, summary.Totals, summary.ParkedByTemperature)
	}
}
