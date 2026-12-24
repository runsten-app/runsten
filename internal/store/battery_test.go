package store

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"runsten/internal/api"
	"runsten/internal/catalog"
	"runsten/internal/core"
	"runsten/internal/derive"
	"runsten/internal/importer"
	"runsten/internal/oauth"
	"runsten/internal/platform/clock"
	"runsten/internal/volvo"
)

// Compare the entire response against the original full-history read.
type periodBattery struct{ *Store }

func (s periodBattery) BatteryHistory(ctx context.Context, a, v string, to time.Time) ([]core.TripRange, api.PricedCharges, error) {
	p, err := s.PeriodEvents(ctx, a, v, time.Time{}, to)
	return core.TripRanges(p.Trips), p.PricedCharges, err
}

func batteryServer(t testing.TB, s *Store, a string, r api.Reader) *api.Server {
	t.Helper()
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	params := core.DefaultParams()
	d := derive.New(s, volvo.Normalizer{}, params, nil, quietLog)

	return api.New(api.Config{
		Sessions: batterySession{account: a}, Reader: r, States: d, Readings: d,
		Clock: clock.NewManual(t0), Catalog: cat, Params: params,
		CapacityParams: core.DefaultCapacityParams(), CostParams: core.DefaultCostParams(), Log: quietLog,
	})
}

func TestBatteryHistory(t *testing.T) {
	ctx := t.Context()
	s, _ := testStore(t)
	a, v := seedBattery(t, s, 1, 30)
	other, _ := seedBattery(t, s, 2, 30)
	if ranges, p, err := s.BatteryHistory(ctx, other, v, t0); err != nil || len(ranges) != 0 || len(p.Charges) != 0 {
		t.Fatalf("other account: %d ranges, %d charges, %v", len(ranges), len(p.Charges), err)
	}
	conn, err := s.SaveConnection(ctx, a, oauth.Credentials{AccessToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddVehicle(ctx, a, conn, "YV1AAAAAAAAA00003")
	if err != nil {
		t.Fatal(err)
	}
	// The latest derived charge starts one hour after the eighth six-hour slot.
	if err := s.SetChargeCost(ctx, a, v, core.EnteredCost{ChargeDetectedAt: hours(-47), AmountMinor: 800, EnergyKWh: some(31)}); err != nil {
		t.Fatal(err)
	}
	before, after := batteryServer(t, s, a, periodBattery{s}), batteryServer(t, s, a, s)
	read := func(h http.Handler) []byte {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/vehicles/"+v+"/battery?tz=Europe%2FParis", nil)
		req.Header.Set("Cookie", "runsten_session=test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%d: %s", w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	// March in UTC, April in Paris. This month has only a range, no charge.
	at := time.Date(2026, 3, 31, 22, 30, 0, 0, time.UTC)
	trip := func(id string, when time.Time) importer.ImportedTrip {
		tr := importedTrip("aximote", id, when)
		tr.Trip.StartRangeKm = some(320)
		return tr
	}
	saveOdometer(t, s, a, v, t0.AddDate(0, -1, 0))
	saveOdometer(t, s, a, second, t0.AddDate(0, -1, 0))
	save := func(id string, trips ...importer.ImportedTrip) {
		if _, err := s.SaveImport(ctx, a, id, trips, nil); err != nil {
			t.Fatal(err)
		}
	}
	save(second, trip("other", at))
	missing, empty, low := trip("missing", at.Add(-time.Hour)), trip("empty", at.Add(-2*time.Hour)), trip("low", at.Add(-3*time.Hour))
	missing.Trip.StartSoC = core.Value[float64]{}
	empty.Trip.StartRangeKm = core.Value[float64]{}
	low.Trip.StartSoC = some(5)
	save(v, missing, empty, low, trip("completion", t0.Add(-time.Hour)))
	for _, km := range []float64{320, 300} {
		corrected := trip("corrected", at)
		corrected.Trip.StartRangeKm = some(km)
		save(v, corrected)
		got := read(after)
		if !bytes.Contains(got, []byte(`"source":"billed"`)) {
			t.Fatal("missing billed estimate")
		}
		if !bytes.Equal(got, read(before)) {
			t.Fatal("battery response differs from PeriodEvents")
		}
		var body struct {
			Months []struct {
				Range struct {
					Median   float64 `json:"median_km"`
					Readings int     `json:"readings"`
				} `json:"range_at_full"`
			} `json:"months"`
		}
		if err := json.Unmarshal(got, &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Months) != 6 || body.Months[0].Range.Readings != 1 || body.Months[0].Range.Median != km/80*100 {
			t.Fatalf("months: %+v", body.Months)
		}
	}
	// Only the low-level pair precedes the boundary. The threshold belongs to Go.
	ranges, p, err := s.BatteryHistory(ctx, a, v, at)
	if err != nil || len(ranges) != 1 || ranges[0].SoC != 5 || len(p.Charges) != 0 {
		t.Fatalf("before cutoff: %+v, %d charges, %v", ranges, len(p.Charges), err)
	}
}
