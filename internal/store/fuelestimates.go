package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"runsten/internal/core"
)

// FuelEstimates implements api.Settings.
func (s *Store) FuelEstimates(ctx context.Context, accountID string) (core.FuelEstimates, error) {
	var out core.FuelEstimates
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		out, err = fuelEstimates(ctx, tx)
		return err
	})
	return out, err
}

func fuelEstimates(ctx context.Context, tx pgx.Tx) (core.FuelEstimates, error) {
	out := core.FuelEstimates{On: true}
	err := tx.QueryRow(ctx, "SELECT coalesce(country, '') FROM fuel_estimates").Scan(&out.Country)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return core.FuelEstimates{}, nil
	case err != nil:
		return core.FuelEstimates{}, fmt.Errorf("fuel estimates: %w", err)
	}
	return out, nil
}

// SetFuelEstimates implements api.Settings.
func (s *Store) SetFuelEstimates(ctx context.Context, accountID string, e core.FuelEstimates) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		if e.On {
			_, err = tx.Exec(ctx, `
				INSERT INTO fuel_estimates (account_id, country) VALUES ($1, nullif($2, ''))
				ON CONFLICT (account_id) DO UPDATE SET country = EXCLUDED.country`, accountID, e.Country)
		} else {
			_, err = tx.Exec(ctx, "DELETE FROM fuel_estimates")
		}
		if err != nil {
			return fmt.Errorf("set fuel estimates: %w", err)
		}
		return nil
	})
}

// FuelPricesWanted tells whether any account wants the average fuel prices.
func (s *Store) FuelPricesWanted(ctx context.Context) (bool, error) {
	var wanted bool
	if err := s.pool.QueryRow(ctx, "SELECT runsten_fuel_prices_wanted()").Scan(&wanted); err != nil {
		return false, fmt.Errorf("fuel prices wanted: %w", err)
	}
	return wanted, nil
}
