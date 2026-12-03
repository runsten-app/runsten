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

// MeterReadings returns the readings of a place's meter, the oldest first: none for
// another account's place.
func (s *Store) MeterReadings(ctx context.Context, accountID, placeID string) ([]core.MeterReading, error) {
	var out []core.MeterReading
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, read_at, index_kwh::double precision FROM meter_readings
			WHERE place_id = $1 ORDER BY read_at`, placeID)
		if err != nil {
			return fmt.Errorf("meter readings: %w", err)
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.MeterReading, error) {
			var r core.MeterReading
			err := row.Scan(&r.ID, &r.At, &r.IndexKWh)
			r.At = r.At.UTC()
			return r, err //nolint:wrapcheck // wrapped below
		})
		if err != nil {
			return fmt.Errorf("meter readings: %w", err)
		}
		return nil
	})
	return out, err
}

// AddMeterReading adds a reading of a place's meter and returns its ID; r.ID is ignored.
// api.ErrNotFound if the account has no such place, api.ErrMeterReadingTaken when the
// place has a reading at that time already, api.ErrTooManyMeterReadings when it has
// api.MaxMeterReadings.
func (s *Store) AddMeterReading(ctx context.Context, accountID, placeID string, r core.MeterReading) (string, error) {
	var id string
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		// The place's row locked: two additions at once cannot both pass the cap.
		var found bool
		if err := tx.QueryRow(ctx, "SELECT true FROM places WHERE id = $1 FOR UPDATE", placeID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return api.ErrNotFound
			}
			return fmt.Errorf("lock place: %w", err)
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM meter_readings WHERE place_id = $1", placeID).Scan(&n); err != nil {
			return fmt.Errorf("count meter readings: %w", err)
		}
		if n >= api.MaxMeterReadings {
			return api.ErrTooManyMeterReadings
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO meter_readings (account_id, place_id, read_at, index_kwh)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			accountID, placeID, r.At.UTC().Truncate(time.Second), r.IndexKWh).Scan(&id)
		var pg *pgconn.PgError
		switch {
		case errors.As(err, &pg) && pg.Code == "23505":
			return api.ErrMeterReadingTaken
		case err != nil:
			return fmt.Errorf("insert meter reading: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// DeleteMeterReading deletes a reading of a place's meter; api.ErrNotFound if the
// account's place has no such reading.
func (s *Store) DeleteMeterReading(ctx context.Context, accountID, placeID, readingID string) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM meter_readings WHERE id = $1 AND place_id = $2", readingID, placeID)
		switch {
		case err != nil:
			return fmt.Errorf("delete meter reading: %w", err)
		case tag.RowsAffected() == 0:
			return api.ErrNotFound
		}
		return nil
	})
}
