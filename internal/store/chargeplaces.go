package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"runsten/internal/api"
	"runsten/internal/core"
)

// movedPlaceAs selects, as alias, the places set by hand of vehicle $1 whose derived
// charge is no longer detected at their charge_detected_at (a change of the detection
// moved it) and whose window overlaps one charge of the vehicle only: that charge is
// theirs. One whose window overlaps several, or none, is kept and takes none, as a trip's
// mark (movedMarkAs).
func movedPlaceAs(alias string) string {
	return strings.NewReplacer("m.", alias+".").Replace(`m.vehicle_id = $1 AND m.charge_detected_at IS NOT NULL
	AND NOT EXISTS (SELECT FROM charges d WHERE d.vehicle_id = $1 AND d.detected_at = m.charge_detected_at)
	AND (SELECT count(*) FROM charges d WHERE d.vehicle_id = $1
		AND d.started_after < m.window_before AND m.window_after < d.ended_before) = 1`)
}

var movedPlace = movedPlaceAs("m")

// markPlaces sets the PlaceMark of the charges, each of vehicles[i]: the place set at
// its detection time, else a moved one (movedPlace) that overlaps it alone among the
// moved ones; an imported charge's by its source and its ID there.
func markPlaces(ctx context.Context, tx pgx.Tx, vehicles []string, charges []core.Charge) error {
	if len(charges) == 0 {
		return nil
	}
	byVehicle := map[string][]int{}
	for i, v := range vehicles {
		byVehicle[v] = append(byVehicle[v], i)
	}
	for v, of := range byVehicle {
		if err := markPlacesOf(ctx, tx, v, charges, of); err != nil {
			return err
		}
	}
	return nil
}

func markPlacesOf(ctx context.Context, tx pgx.Tx, vehicleID string, charges []core.Charge, of []int) error {
	idx := make([]int32, len(of))
	detected := make([]*time.Time, len(of))
	after := make([]*time.Time, len(of))
	before := make([]*time.Time, len(of))
	source := make([]*string, len(of))
	sourceID := make([]*string, len(of))
	for j, i := range of {
		c := &charges[i]
		idx[j] = int32(i) //nolint:gosec // a read of charges, far below 2^31
		if c.Import.OK {
			source[j], sourceID[j] = &c.Import.V.Source, &c.Import.V.SourceID
			continue
		}
		detected[j], after[j], before[j] = &c.DetectedAt, &c.Start.After, &c.End.Before
	}
	rows, err := tx.Query(ctx, `
		WITH c (i, detected_at, a, b, source, source_id) AS (
			SELECT * FROM unnest($2::int[], $3::timestamptz[], $4::timestamptz[], $5::timestamptz[], $6::text[], $7::text[]))
		SELECT c.i, m.place_id::text, true FROM c JOIN charge_places m ON m.vehicle_id = $1
			AND (m.charge_detected_at = c.detected_at OR (m.source = c.source AND m.source_id = c.source_id))
		UNION ALL
		SELECT c.i, m.place_id::text, false FROM c JOIN charge_places m ON c.detected_at IS NOT NULL
			AND m.window_after < c.b AND c.a < m.window_before AND `+movedPlace+`
		WHERE NOT EXISTS (SELECT FROM charge_places x WHERE x.vehicle_id = $1 AND x.charge_detected_at = c.detected_at)`,
		vehicleID, idx, detected, after, before, source, sourceID)
	if err != nil {
		return fmt.Errorf("charge places: %w", err)
	}
	moved := map[int]int{} // the moved places overlapping each charge
	var i int
	var place *string
	var exact bool
	_, err = pgx.ForEachRow(rows, []any{&i, &place, &exact}, func() error {
		if !exact {
			moved[i]++
		}
		m := core.PlaceMark{}
		if place != nil {
			m.PlaceID = core.Value[string]{V: *place, OK: true}
		}
		charges[i].PlaceMark = core.Value[core.PlaceMark]{V: m, OK: true}
		return nil
	})
	if err != nil {
		return fmt.Errorf("charge places: %w", err)
	}
	// Two moved places overlapping one charge: neither is known to be its.
	for i, n := range moved {
		if n > 1 {
			charges[i].PlaceMark = core.Value[core.PlaceMark]{}
		}
	}
	return nil
}

// SetChargePlace implements api.ChargePlaces: it sets the place of the vehicle's charge
// by hand, or, mark absent, deletes the one set, giving the charge back to its position.
// api.ErrNotFound if ref names no charge of the vehicle, or the place none of the
// account.
func (s *Store) SetChargePlace(ctx context.Context, accountID, vehicleID string, ref api.EventRef, mark core.Value[core.PlaceMark]) error {
	var place *string
	if mark.OK && mark.V.PlaceID.OK {
		place = &mark.V.PlaceID.V
	}
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		return setChargePlace(ctx, tx, accountID, vehicleID, ref, mark.OK, place)
	})
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg) && pg.Code == "23503": // the place is not the account's, or gone
		return api.ErrNotFound
	case err != nil && !errors.Is(err, api.ErrNotFound):
		return fmt.Errorf("set charge place: %w", err)
	}
	return err
}

func setChargePlace(ctx context.Context, tx pgx.Tx, accountID, vehicleID string, ref api.EventRef, set bool, place *string) error {
	if ref.Source != "" {
		var found bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM imported_charges WHERE vehicle_id = $1 AND source = $2 AND source_id = $3)`,
			vehicleID, ref.Source, ref.SourceID).Scan(&found)
		switch {
		case err != nil:
			return fmt.Errorf("imported charge: %w", err)
		case !found:
			return api.ErrNotFound
		}
		if _, err := tx.Exec(ctx, `DELETE FROM charge_places WHERE vehicle_id = $1 AND source = $2 AND source_id = $3`,
			vehicleID, ref.Source, ref.SourceID); err != nil {
			return fmt.Errorf("delete charge place: %w", err)
		}
		if !set {
			return nil
		}
		// Upserted: another write of the same charge may have inserted since the delete.
		_, err = tx.Exec(ctx, `INSERT INTO charge_places (account_id, vehicle_id, source, source_id, place_id) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (vehicle_id, source, source_id) WHERE source IS NOT NULL
			DO UPDATE SET place_id = EXCLUDED.place_id, set_at = now()`,
			accountID, vehicleID, ref.Source, ref.SourceID, place)
		return err //nolint:wrapcheck // wrapped by SetChargePlace
	}
	var after, before time.Time
	err := tx.QueryRow(ctx, `SELECT started_after, ended_before FROM charges WHERE vehicle_id = $1 AND detected_at = $2`,
		vehicleID, ref.DetectedAt).Scan(&after, &before)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return api.ErrNotFound
	case err != nil:
		return fmt.Errorf("charge: %w", err)
	}
	// The charge's place, and the moved one it takes, as markPlaces does: else that one
	// would come back. Two moved ones overlapping the charge are neither its: both are kept.
	_, err = tx.Exec(ctx, `DELETE FROM charge_places m WHERE m.vehicle_id = $1 AND (m.charge_detected_at = $2
		OR (m.window_after < $4 AND $3 < m.window_before AND `+movedPlace+`
			AND NOT EXISTS (SELECT FROM charge_places o WHERE o.id <> m.id
				AND o.window_after < $4 AND $3 < o.window_before AND `+movedPlaceAs("o")+`)))`,
		vehicleID, ref.DetectedAt, after, before)
	if err != nil {
		return fmt.Errorf("delete charge place: %w", err)
	}
	if !set {
		return nil
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO charge_places (account_id, vehicle_id, charge_detected_at, window_after, window_before, place_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (vehicle_id, charge_detected_at) WHERE charge_detected_at IS NOT NULL
		DO UPDATE SET window_after = EXCLUDED.window_after, window_before = EXCLUDED.window_before,
			place_id = EXCLUDED.place_id, set_at = now()`, accountID, vehicleID, ref.DetectedAt, after, before, place)
	return err //nolint:wrapcheck // wrapped by SetChargePlace
}
