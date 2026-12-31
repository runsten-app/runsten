package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/core"
)

// refuelCountries reads the countries corrected for the refuels of a vehicle, with the ID
// of each.
func refuelCountries(ctx context.Context, tx pgx.Tx, vehicleID string) (entered []core.RefuelCountry, ids []string, err error) {
	rows, err := tx.Query(ctx, `
		SELECT id, refuel_detected_at, window_after, window_before, country
		FROM refuel_countries WHERE vehicle_id = $1 ORDER BY window_after, refuel_detected_at`, vehicleID)
	if err != nil {
		return nil, nil, fmt.Errorf("refuel countries: %w", err)
	}
	var id string
	var c core.RefuelCountry
	_, err = pgx.ForEachRow(rows, []any{&id, &c.RefuelDetectedAt, &c.WindowAfter, &c.WindowBefore, &c.Country}, func() error {
		entered, ids = append(entered, c), append(ids, id)
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("refuel countries: %w", err)
	}
	return entered, ids, nil
}

// SetRefuelCountry implements api.Refuels.
func (s *Store) SetRefuelCountry(ctx context.Context, accountID, vehicleID string, detectedAt time.Time, country string) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if err := lockPrices(ctx, tx, accountID); err != nil {
			return err
		}
		refuels, err := scanRefuels(ctx, tx, vehicleID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(refuels, func(r core.Refuel) bool { return r.DetectedAt.Equal(detectedAt) })
		if i < 0 {
			return api.ErrNotFound
		}
		entered, ids, err := refuelCountries(ctx, tx, vehicleID)
		if err != nil {
			return err
		}
		// The one it takes, even by its window: else that one would come back.
		if j := core.AttachRefuelCountries(refuels, entered)[i]; j >= 0 {
			if _, err := tx.Exec(ctx, "DELETE FROM refuel_countries WHERE id = $1", ids[j]); err != nil {
				return fmt.Errorf("delete refuel country: %w", err)
			}
		}
		if country == "" {
			return nil
		}
		w := refuels[i].Window()
		if _, err := tx.Exec(ctx, `
			INSERT INTO refuel_countries (account_id, vehicle_id, refuel_detected_at, window_after, window_before, country)
			VALUES ($1, $2, $3, $4, $5, $6)`, accountID, vehicleID, detectedAt, w.After, w.Before, country); err != nil {
			return fmt.Errorf("save refuel country: %w", err)
		}
		return nil
	})
}
