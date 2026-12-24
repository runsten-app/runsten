package store

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/auth"
	"runsten/internal/catalog"
	"runsten/internal/core"
	"runsten/internal/derive"
	"runsten/internal/platform/clock"
	"runsten/internal/volvo"
)

type batterySession struct {
	api.Sessions
	account string
}

func (s batterySession) Authenticate(context.Context, string) (auth.Session, error) {
	return auth.Session{AccountID: s.account}, nil
}

// The older half precedes collection. Keep both halves useful to the monthly
// range series, with rated estimates from imports and power spans thereafter.
func seedBattery(b *testing.B, s *Store, i, days int) (string, string) {
	b.Helper()
	a, v := newVehicle(b, s, "token", fmt.Sprintf("YV1AAAAAAAAA%05d", i))
	ctx := b.Context()
	err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		const history = `WITH history AS (
			SELECT n, $3::timestamptz - n * interval '6 hours' AS t, n > $4::int * 2 AS imported
			FROM generate_series(1, $4::int * 4) n
		) `
		for _, q := range []string{
			`INSERT INTO imported_trips (account_id, vehicle_id, source, source_id, imported_at,
				started_at, ended_at, start_soc, start_range_km, distance_km)
			SELECT $1, $2, 'teslamate', n::text, $3, t, t + interval '30 min', 60, 240, 20
			FROM history WHERE imported`,
			`INSERT INTO trips (account_id, vehicle_id, sources, detected_at, reconstructed,
				started_after, started_before, ended_after, ended_before, start_soc, start_range_km, distance_km)
			SELECT $1, $2, ARRAY['volvo'], t, false, t, t, t + interval '30 min', t + interval '30 min', 60, 230, 20
			FROM history WHERE NOT imported`,
			`INSERT INTO imported_charges (account_id, vehicle_id, source, source_id, imported_at,
				started_at, ended_at, charge_type, start_soc, end_soc, energy_measured_kwh,
				start_range_km, end_range_km, end_usable_soc)
			SELECT $1, $2, 'teslamate', n::text, $3, t + interval '1 hour', t + interval '3 hours',
				'AC', 30, 70, 30, 120, 280, 70
			FROM history WHERE imported AND n % 8 = 0`,
			`INSERT INTO charges (account_id, vehicle_id, sources, detected_at, reconstructed,
				started_after, started_before, ended_after, ended_before, charge_type, start_soc, end_soc,
				energy_power_kwh, span_start_soc, span_end_soc, span_energy_kwh, span_max_gap_s, span_duration_s)
			SELECT $1, $2, ARRAY['volvo'], t + interval '1 hour', false,
				t + interval '1 hour', t + interval '1 hour', t + interval '3 hours', t + interval '3 hours',
				'DC', 30, 70, 30, 30, 70, 30, 60, 7200
			FROM history WHERE NOT imported AND n % 8 = 0`,
		} {
			_, err := tx.Exec(ctx, history+q, a, v, t0, days)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	return a, v
}

func BenchmarkBattery(b *testing.B) {
	ctx := b.Context()
	s, url := testStore(b)
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		b.Fatal(err)
	}
	defer admin.Close(ctx)
	cat, err := catalog.Load()
	if err != nil {
		b.Fatal(err)
	}
	for i := range 5 {
		seedBattery(b, s, i, 1825)
	}
	sizes := []int{30, 365, 1825}
	accounts, vehicles := make([]string, len(sizes)), make([]string, len(sizes))
	for i, days := range sizes {
		accounts[i], vehicles[i] = seedBattery(b, s, i+5, days)
	}
	if _, err := admin.Exec(ctx, "ANALYZE"); err != nil {
		b.Fatal(err)
	}
	for i, days := range sizes {
		a, v := accounts[i], vehicles[i]
		b.Run(fmt.Sprintf("%dd", days), func(b *testing.B) {
			ctx := b.Context()
			params, cp := core.DefaultParams(), core.DefaultCapacityParams()
			cp.CostParams = core.DefaultCostParams()
			d := derive.New(s, volvo.Normalizer{}, params, nil, quietLog)
			server := api.New(api.Config{
				Sessions: batterySession{account: a}, Reader: s, States: d, Readings: d,
				Clock: clock.NewManual(t0), Catalog: cat, Params: params,
				CapacityParams: cp, CostParams: cp.CostParams, Log: quietLog,
			})
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/vehicles/"+v+"/battery", nil)
			req.Header.Set("Cookie", "runsten_session=test")
			read := func(b *testing.B) api.Period {
				p, err := s.PeriodEvents(ctx, a, v, time.Time{}, t0)
				if err != nil {
					b.Fatal(err)
				}
				return p
			}
			p := read(b)
			if len(p.Trips) != 4*days || len(p.Charges) != days/2 {
				b.Fatalf("got %d trips and %d charges", len(p.Trips), len(p.Charges))
			}
			billed := make([]core.Value[core.BilledEnergy], len(p.Charges))
			trend := func(b *testing.B) core.Trend {
				t, err := core.CapacityTrend(p.Charges, billed, p.Trips, core.Value[core.Capacity]{}, params, cp, time.UTC)
				if err != nil {
					b.Fatal(err)
				}
				return t
			}
			t := trend(b)
			if !t.Rated || len(t.Estimates) != len(p.Charges) || len(t.Months) == 0 || !t.Months[0].Range.OK || !t.Months[len(t.Months)-1].Range.OK {
				b.Fatal("missing estimates or monthly range")
			}
			if testing.Verbose() {
				batteryPlans(b, s, a, v)
			}
			full := p.Trips
			p.Trips = batteryRangeTrips(b, s, a, v)
			if !reflect.DeepEqual(t, trend(b)) {
				b.Fatal("projection changed trend")
			}
			p.Trips = full
			b.Run("FullTrips", func(b *testing.B) {
				for b.Loop() {
					if _, err := s.queryTrips(ctx, a, tripEvents, periodEvents(tripEvents), v, time.Time{}, t0); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("RangeTrips", func(b *testing.B) {
				for b.Loop() {
					batteryRangeTrips(b, s, a, v)
				}
			})
			b.Run("HTTP", func(b *testing.B) {
				for b.Loop() {
					w := httptest.NewRecorder()
					server.ServeHTTP(w, req.Clone(ctx))
					if w.Code != http.StatusOK {
						b.Fatalf("%d: %s", w.Code, w.Body)
					}
				}
			})
			b.Run("PeriodEvents", func(b *testing.B) {
				for b.Loop() {
					read(b)
				}
			})
			b.Run("CapacityTrend", func(b *testing.B) {
				for b.Loop() {
					trend(b)
				}
			})
		})
	}
}

// CapacityTrend uses only these three trip fields. Keep its threshold in Go.
const rangeTrips = `SELECT started_after, start_soc, start_range_km FROM ` + tripEvents + `
	WHERE vehicle_id = $1 AND started_after < $2 AND start_soc IS NOT NULL AND start_range_km IS NOT NULL`

func batteryRangeTrips(b *testing.B, s *Store, a, v string) []core.Trip {
	ctx := b.Context()
	var trips []core.Trip
	err := s.readInAccount(ctx, a, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, rangeTrips, v, t0)
		if err != nil {
			return err
		}
		type sample struct {
			At      time.Time
			Soc, Km float64
		}
		samples, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sample])
		if err != nil {
			return err
		}
		trips = make([]core.Trip, len(samples))
		for i, r := range samples {
			trips[i].Start.After = r.At
			trips[i].StartSoC = some(r.Soc)
			trips[i].StartRangeKm = some(r.Km)
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	return trips
}

// Explain the scanners' actual projections under the same role and RLS settings.
type batteryPlanTx struct {
	pgx.Tx
	b *testing.B
}

func (tx batteryPlanTx) Query(ctx context.Context, q string, args ...any) (pgx.Rows, error) {
	rows, err := tx.Tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+q, args...)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, line := range lines {
		tx.b.Log(line)
	}
	return tx.Tx.Query(ctx, q, args...)
}

func batteryPlans(b *testing.B, s *Store, a, v string) {
	ctx := b.Context()
	err := s.readInAccount(ctx, a, func(tx pgx.Tx) error {
		plan := batteryPlanTx{tx, b}
		args := []any{v, time.Time{}, t0}
		rows, err := plan.Query(ctx, periodStart, args...)
		if err != nil {
			return err
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := scanTrips(ctx, plan, tripEvents, periodEvents(tripEvents), args...); err != nil {
			return err
		}
		if _, err := scanChargesOf(ctx, plan, chargeEvents, periodEvents(chargeEvents), args...); err != nil {
			return err
		}
		rows, err = plan.Query(ctx, rangeTrips, v, t0)
		if err != nil {
			return err
		}
		rows.Close()
		return rows.Err()
	})
	if err != nil {
		b.Fatal(err)
	}
}
