package api

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"runsten/internal/core"
)

// factorTrips are n trips of the vehicle over the two years before t0, one every few days,
// at a consumption the conditions set, as the core's fit reads them: the seasons'
// temperature, lengths from 3 to 60 km, speeds growing with the length. Deterministic.
func factorTrips(n int) []core.Trip {
	var trips []core.Trip
	step := 730 * 24 * time.Hour / time.Duration(n)
	start := t0.AddDate(-2, 0, 0)
	for i := range n {
		at := start.Add(time.Duration(i) * step)
		temp := 12 - 14*math.Cos(2*math.Pi*float64(at.YearDay())/365) + float64(i%7) - 3
		km := 3 + float64((i*37)%58)
		v := 20 + 0.9*km + float64((i*13)%11)
		c := 15 + 8/km + 0.0006*v*v + 0.35*math.Max(0, 15-temp) + float64((i*7)%5-2)*0.8
		end := at.Add(time.Duration(km / v * float64(time.Hour)))
		trips = append(trips, core.Trip{
			DetectedAt: end, Start: core.Bounds{After: at, Before: at}, End: core.Bounds{After: end, Before: end},
			Sources: fromVolvo, DistanceKm: some(km), EnergyKWh: some(c * km / 100), OutsideTempC: some(temp),
		})
	}
	return trips
}

func TestConsumptionFactorsJSON(t *testing.T) {
	e, c := readerEnv(t)
	base := e.api.URL + "/api/v1/vehicles/"
	e.reader.trips[chosen] = factorTrips(400)
	period := "?from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z"

	resp, body := get(t, noFollow(), base+chosen+"/consumption-factors"+period, c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "consumption-factors.json", body)
	var f consumptionFactorsJSON
	if err := json.Unmarshal([]byte(body), &f); err != nil {
		t.Fatal(err)
	}
	// The fit's window is the 24 months before to; January was cold, and it adds up.
	if f.Status != "ok" || !f.Fit.From.Equal(time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)) || f.Fit.Trips == 0 || len(f.Factors) != 4 {
		t.Fatalf("%+v", f)
	}
	sum := *f.UsualKWhPer100km + *f.RestKWhPer100km
	for _, x := range f.Factors {
		if x.EffectKWhPer100km != nil {
			sum += *x.EffectKWhPer100km
		}
	}
	if math.Abs(sum-*f.ActualKWhPer100km) > 1e-9 {
		t.Errorf("%v does not add up to %v", sum, *f.ActualKWhPer100km)
	}
	if cold := f.Factors[0]; cold.Factor != "cold" || cold.Status != "ok" || !cold.Significant || *cold.EffectKWhPer100km <= 0 {
		t.Errorf("cold: %+v", cold)
	}

	// Without from, the period is the fit's window; the history the account does not see
	// is read by neither.
	e.server.Limits = &historyLimit{account: account, from: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)}
	_, body = get(t, noFollow(), base+chosen+"/consumption-factors", c)
	var limited consumptionFactorsJSON
	if err := json.Unmarshal([]byte(body), &limited); err != nil {
		t.Fatal(err)
	}
	if !limited.From.Equal(limited.Fit.From) || !limited.Fit.From.Equal(time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)) ||
		limited.Fit.Trips >= f.Fit.Trips || limited.Period.TripsTotal != limited.Fit.Trips {
		t.Errorf("limited: %+v", limited)
	}
	e.server.Limits = nil

	// A vehicle with a day of trips: too few.
	_, body = get(t, noFollow(), base+car+"/consumption-factors", c)
	var few consumptionFactorsJSON
	if err := json.Unmarshal([]byte(body), &few); err != nil || few.Status != "not_enough_trips" || few.UsualKWhPer100km != nil ||
		few.Fit.MinTrips != 100 || few.TripLengthAndSpeed.ok {
		t.Errorf("few trips: %s", body)
	}
	// A plug-in hybrid: no consumption.
	e.reader.current[chosen] = []core.Record{{FetchedAt: h(5, 0), CheckedAt: h(5, 0), Snapshot: details("V60", 2027, 18.819, false)}}
	_, body = get(t, noFollow(), base+chosen+"/consumption-factors"+period, c)
	var hybrid consumptionFactorsJSON
	if err := json.Unmarshal([]byte(body), &hybrid); err != nil || hybrid.Status != "no_consumption" || hybrid.ActualKWhPer100km != nil ||
		len(hybrid.Factors) != 4 || hybrid.Factors[0].EffectKWhPer100km != nil || hybrid.Factors[0].Significant ||
		hybrid.Factors[0].Status != "not_told" || hybrid.Factors[0].PeriodMean != nil || hybrid.Fit.Trips != 0 {
		t.Errorf("plug-in hybrid: %s", body)
	}

	// Errors.
	resp, body = get(t, noFollow(), base+chosen+"/consumption-factors?from=2026-01-01T00:00:00Z&to=2026-01-01T00:00:00Z", c)
	if resp.status != http.StatusBadRequest {
		t.Errorf("from = to: %d %s", resp.status, body)
	}
	wantError(t, body, codeInvalidParameter)
	if resp, _ := get(t, noFollow(), base+foreign+"/consumption-factors", c); resp.status != http.StatusNotFound {
		t.Errorf("another account's vehicle: %d", resp.status)
	}
	e.server.Reader = &failingEvents{memReader: e.reader}
	defer func() { e.server.Reader = e.reader }()
	// A car (not the plug-in hybrid, whose events are never read).
	if resp, body := get(t, noFollow(), base+car+"/consumption-factors", c); resp.status != http.StatusInternalServerError {
		t.Errorf("events not read: %d %s", resp.status, body)
	}
}
