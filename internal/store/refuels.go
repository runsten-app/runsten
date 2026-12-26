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

func insertRefuel(ctx context.Context, tx pgx.Tx, accountID, vehicleID string, r core.Refuel) error {
	pos := latLon(r.Position)
	_, err := tx.Exec(ctx, `
		INSERT INTO refuels (account_id, vehicle_id, detected_at, filled_after, filled_before,
			level_before_l, level_after_l, burned_l, odometer_km, lat, lon, sources)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		accountID, vehicleID, r.DetectedAt, r.Filled.After, r.Filled.Before,
		r.LevelBeforeL, r.LevelAfterL, opt(r.BurnedL), opt(r.OdometerKm), pos[0], pos[1], r.Sources)
	if err != nil {
		return fmt.Errorf("insert refuel: %w", err)
	}
	return nil
}

// Refuels implements api.Refuels.
func (s *Store) Refuels(ctx context.Context, accountID, vehicleID string) (api.RefuelHistory, error) {
	var out api.RefuelHistory
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		if out.Currency, err = currency(ctx, tx); err != nil {
			return err
		}
		if out.Places, err = queryPlaces(ctx, tx, "TRUE"); err != nil {
			return err
		}
		refuels, costs, err := refuelsAndCosts(ctx, tx, vehicleID)
		if err != nil {
			return err
		}
		out.Refuels = refuels
		out.Costs, out.Orphans = core.AttachRefuelCosts(refuels, refuelCostsOf(costs))
		if out.Estimates, err = fuelEstimates(ctx, tx); err != nil || !out.Estimates.On {
			return err
		}
		countries, _, err := refuelCountries(ctx, tx, vehicleID)
		if err != nil {
			return err
		}
		out.Countries = make([]string, len(refuels))
		for i, j := range core.AttachRefuelCountries(refuels, countries) {
			if j >= 0 {
				out.Countries[i] = countries[j].Country
			}
		}
		return nil
	})
	return out, err
}

// refuelsAndCosts reads all the refuels of a vehicle, oldest first, and all their entered
// costs: a car makes a hundred or two a year, so that its whole history attaches them
// without choosing the ones that decide, as the charges must (EnteredCostsFor).
func refuelsAndCosts(ctx context.Context, tx pgx.Tx, vehicleID string) ([]core.Refuel, []api.EnteredRefuelCost, error) {
	refuels, err := scanRefuels(ctx, tx, vehicleID)
	if err != nil {
		return nil, nil, err
	}
	costs, err := scanRefuelCosts(ctx, tx, "vehicle_id = $1 ORDER BY window_after, refuel_detected_at", vehicleID)
	return refuels, costs, err
}

func scanRefuels(ctx context.Context, tx pgx.Tx, vehicleID string) ([]core.Refuel, error) {
	rows, err := tx.Query(ctx, `
		SELECT detected_at, filled_after, filled_before, level_before_l, level_after_l, burned_l, odometer_km, lat, lon, sources
		FROM refuels WHERE vehicle_id = $1 ORDER BY filled_before, detected_at`, vehicleID)
	if err != nil {
		return nil, fmt.Errorf("refuels: %w", err)
	}
	var out []core.Refuel
	var r core.Refuel
	var burned, odo, lat, lon *float64
	var sources []string
	_, err = pgx.ForEachRow(rows, []any{
		&r.DetectedAt, &r.Filled.After, &r.Filled.Before, &r.LevelBeforeL, &r.LevelAfterL, &burned, &odo, &lat, &lon, &sources,
	}, func() error {
		out = append(out, core.Refuel{
			DetectedAt: r.DetectedAt.UTC(), Filled: core.Bounds{After: r.Filled.After.UTC(), Before: r.Filled.Before.UTC()},
			LevelBeforeL: r.LevelBeforeL, LevelAfterL: r.LevelAfterL, BurnedL: val(burned), OdometerKm: val(odo),
			Position: position(lat, lon), Sources: slices.Clone(sources),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("refuels: %w", err)
	}
	return out, nil
}

func scanRefuelCosts(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]api.EnteredRefuelCost, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, vehicle_id, refuel_detected_at, window_after, window_before, amount_minor, litres, note, entered_at
		FROM refuel_costs WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("refuel costs: %w", err)
	}
	var out []api.EnteredRefuelCost
	var e api.EnteredRefuelCost
	var litres *float64
	_, err = pgx.ForEachRow(rows, []any{
		&e.ID, &e.VehicleID, &e.RefuelDetectedAt, &e.WindowAfter, &e.WindowBefore, &e.AmountMinor, &litres, &e.Note, &e.EnteredAt,
	}, func() error {
		out = append(out, api.EnteredRefuelCost{
			ID: e.ID, VehicleID: e.VehicleID, EnteredAt: e.EnteredAt.UTC(),
			RefuelCost: core.RefuelCost{
				RefuelDetectedAt: e.RefuelDetectedAt.UTC(), WindowAfter: e.WindowAfter.UTC(), WindowBefore: e.WindowBefore.UTC(),
				AmountMinor: e.AmountMinor, Litres: val(litres), Note: e.Note,
			},
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("refuel costs: %w", err)
	}
	return out, nil
}

func refuelCostsOf(rows []api.EnteredRefuelCost) []core.RefuelCost {
	out := make([]core.RefuelCost, len(rows))
	for i, r := range rows {
		out[i] = r.RefuelCost
	}
	return out
}

// findRefuel returns the vehicle's refuel detected at detectedAt, and the ID of the
// entered cost it takes, empty without one; api.ErrNotFound without such a refuel.
func findRefuel(ctx context.Context, tx pgx.Tx, vehicleID string, detectedAt time.Time) (core.Refuel, string, error) {
	refuels, costs, err := refuelsAndCosts(ctx, tx, vehicleID)
	if err != nil {
		return core.Refuel{}, "", err
	}
	i := slices.IndexFunc(refuels, func(r core.Refuel) bool { return r.DetectedAt.Equal(detectedAt) })
	if i < 0 {
		return core.Refuel{}, "", api.ErrNotFound
	}
	attached, _ := core.AttachRefuelCosts(refuels, refuelCostsOf(costs))
	for _, c := range costs { // the detection times of a vehicle's costs are unique
		if attached[i].OK && c.RefuelDetectedAt.Equal(attached[i].V.RefuelDetectedAt) {
			return refuels[i], c.ID, nil
		}
	}
	return refuels[i], "", nil
}

// SetRefuelCost implements api.Refuels. It replaces the cost the refuel takes, even one
// attached by its window, which moves to the refuel's detection time (SetChargeCost).
func (s *Store) SetRefuelCost(ctx context.Context, accountID, vehicleID string, e core.RefuelCost) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if err := lockPrices(ctx, tx, accountID); err != nil {
			return err
		}
		r, costID, err := findRefuel(ctx, tx, vehicleID, e.RefuelDetectedAt)
		if err != nil {
			return err
		}
		w := r.Window()
		if costID != "" {
			_, err = tx.Exec(ctx, `
				UPDATE refuel_costs SET refuel_detected_at = $2, window_after = $3, window_before = $4,
					amount_minor = $5, litres = $6, note = $7, entered_at = now()
				WHERE id = $1`, costID, r.DetectedAt, w.After, w.Before, e.AmountMinor, opt(e.Litres), e.Note)
		} else {
			_, err = tx.Exec(ctx, `
				INSERT INTO refuel_costs (account_id, vehicle_id, refuel_detected_at, window_after, window_before,
					amount_minor, litres, note)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
				accountID, vehicleID, r.DetectedAt, w.After, w.Before, e.AmountMinor, opt(e.Litres), e.Note)
		}
		if err != nil {
			return fmt.Errorf("save refuel cost: %w", err)
		}
		return nil
	})
}

// DeleteRefuelCost implements api.Refuels.
func (s *Store) DeleteRefuelCost(ctx context.Context, accountID, vehicleID string, detectedAt time.Time) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		_, costID, err := findRefuel(ctx, tx, vehicleID, detectedAt)
		switch {
		case err != nil:
			return err
		case costID == "":
			return api.ErrNotFound
		}
		return deleteRefuelCost(ctx, tx, costID)
	})
}

// DeleteEnteredRefuelCost implements api.Refuels.
func (s *Store) DeleteEnteredRefuelCost(ctx context.Context, accountID, costID string) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error { return deleteRefuelCost(ctx, tx, costID) })
}

func deleteRefuelCost(ctx context.Context, tx pgx.Tx, costID string) error {
	tag, err := tx.Exec(ctx, "DELETE FROM refuel_costs WHERE id = $1", costID)
	switch {
	case err != nil:
		return fmt.Errorf("delete refuel cost: %w", err)
	case tag.RowsAffected() == 0:
		return api.ErrNotFound
	}
	return nil
}

// OrphanRefuelCosts implements api.Refuels.
func (s *Store) OrphanRefuelCosts(ctx context.Context, accountID string) ([]api.EnteredRefuelCost, error) {
	var out []api.EnteredRefuelCost
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		all, err := scanRefuelCosts(ctx, tx, "TRUE ORDER BY window_after DESC, refuel_detected_at DESC, id")
		if err != nil {
			return err
		}
		orphans := map[string][]core.RefuelCost{} // by vehicle
		for _, c := range all {
			if _, done := orphans[c.VehicleID]; !done {
				refuels, costs, err := refuelsAndCosts(ctx, tx, c.VehicleID)
				if err != nil {
					return err
				}
				_, orphans[c.VehicleID] = core.AttachRefuelCosts(refuels, refuelCostsOf(costs))
			}
			if slices.Contains(orphans[c.VehicleID], c.RefuelCost) {
				out = append(out, c)
			}
		}
		return nil
	})
	return out, err
}

// AttachRefuelCost implements api.Refuels.
func (s *Store) AttachRefuelCost(ctx context.Context, accountID, costID, vehicleID string, detectedAt time.Time) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		costs, err := scanRefuelCosts(ctx, tx, "id = $1 FOR UPDATE", costID)
		switch {
		case err != nil:
			return err
		case len(costs) == 0:
			return api.ErrNotFound
		}
		r, taken, err := findRefuel(ctx, tx, vehicleID, detectedAt)
		switch {
		case err != nil:
			return err
		case taken != "" && taken != costID:
			return api.ErrRefuelHasCost
		}
		w := r.Window()
		_, err = tx.Exec(ctx, `
			UPDATE refuel_costs SET vehicle_id = $2, refuel_detected_at = $3, window_after = $4, window_before = $5
			WHERE id = $1`, costID, vehicleID, r.DetectedAt, w.After, w.Before)
		if err != nil {
			return fmt.Errorf("attach refuel cost: %w", err)
		}
		return nil
	})
}
