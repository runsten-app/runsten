package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"runsten/internal/api"
	"runsten/internal/core"
)

// PutMeasurement replaces the whole observation atomically. Both references
// include the account, even for an update of an existing key.
func (s *Store) PutMeasurement(ctx context.Context, account string, m core.ChargingMeasurement) error {
	err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO charging_measurements
			(account_id,source,instance,external_key,charger,place_id,vehicle_id,started_at,ended_at,kwh,resolution_kwh,coverage,method)
			VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (account_id,source,instance,external_key) DO UPDATE SET
			(charger,place_id,vehicle_id,started_at,ended_at,kwh,resolution_kwh,coverage,method)=
			(excluded.charger,excluded.place_id,excluded.vehicle_id,excluded.started_at,excluded.ended_at,excluded.kwh,
			excluded.resolution_kwh,excluded.coverage,excluded.method)`,
			account, m.Source, m.Instance, m.ExternalKey, m.Charger, m.PlaceID, m.VehicleID, m.Start, m.End, m.KWh, m.ResolutionKWh, m.Coverage, m.Method)
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return api.ErrNotFound
	}
	return err
}

// DeleteMeasurement also succeeds when the observation has already been withdrawn.
func (s *Store) DeleteMeasurement(ctx context.Context, account string, k core.MeasurementKey) error {
	return s.inAccount(ctx, account, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM charging_measurements WHERE account_id=$1 AND source=$2 AND instance=$3 AND external_key=$4`, account, k.Source, k.Instance, k.ExternalKey)
		return err //nolint:wrapcheck // wrapped by inAccount
	})
}

// Keep a failed optional read from aborting the transaction that supplies
// the charge, including the response to an already committed place or cost edit.
// A nested pgx transaction is a savepoint in the same repeatable-read snapshot.
func enrichCharges(ctx context.Context, tx pgx.Tx, vehicle string, p api.PricedCharges) error {
	if len(p.Charges) == 0 || len(p.Places) == 0 {
		return nil
	}
	err := pgx.BeginFunc(ctx, tx, func(inner pgx.Tx) error {
		return matchMeasurements(ctx, inner, vehicle, p.Charges, p.Places)
	})
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || tx.Conn().PgConn().TxStatus() != 'T' {
		return fmt.Errorf("reading charger sessions: %w", err)
	}
	for i := range p.Charges {
		p.Charges[i].Measurement = core.MeasurementMatch{Reason: "unavailable"}
	}
	return nil
}

// Only measurements touching this page can affect it. Expand back out from
// their full intervals to all competing charges, including imports and other
// vehicles, under the same repeatable-read snapshot as the page.
func matchMeasurements(ctx context.Context, tx pgx.Tx, vehicle string, page []core.Charge, places []core.Place) error {
	var starts, ends []time.Time
	for _, c := range page {
		if _, ok := core.PlaceOf(c, places); ok {
			starts = append(starts, c.Start.After)
			ends = append(ends, c.End.Before)
		}
	}
	if len(starts) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT source,instance,external_key,charger,place_id::text,coalesce(vehicle_id::text,''),
			started_at,ended_at,kwh,resolution_kwh,coverage,method
			FROM charging_measurements WHERE (vehicle_id IS NULL OR vehicle_id=$1)
			AND tstzrange(started_at,ended_at) && (SELECT range_agg(tstzrange(a,b)) FROM unnest($2::timestamptz[],$3::timestamptz[]) w(a,b))
			ORDER BY source,instance,external_key`, vehicle, starts, ends)
	if err != nil {
		return fmt.Errorf("reading measurements: %w", err)
	}
	var observations []core.ChargingMeasurement
	var m core.ChargingMeasurement
	starts, ends = nil, nil
	_, err = pgx.ForEachRow(rows, []any{&m.Source, &m.Instance, &m.ExternalKey, &m.Charger, &m.PlaceID, &m.VehicleID, &m.Start, &m.End, &m.KWh, &m.ResolutionKWh, &m.Coverage, &m.Method}, func() error {
		observations = append(observations, m)
		starts = append(starts, m.Start)
		ends = append(ends, m.End)
		return nil
	})
	if err != nil {
		return fmt.Errorf("scanning measurements: %w", err)
	}
	if len(observations) == 0 {
		return nil
	}
	candidates, vehicles, err := scanVehicleCharges(ctx, tx, chargeEvents, `tstzrange(started_after,ended_before) &&
			(SELECT range_agg(tstzrange(a,b)) FROM unnest($1::timestamptz[],$2::timestamptz[]) w(a,b))`, starts, ends)
	if err != nil {
		return err
	}
	core.MatchMeasurements(page, vehicle, places, observations, func(yield func(string, core.Charge) bool) {
		for i, c := range candidates {
			if !yield(vehicles[i], c) {
				return
			}
		}
	})
	return nil
}
