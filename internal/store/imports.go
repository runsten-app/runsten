package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/core"
	"runsten/internal/importer"
)

// ErrNotImported is returned for an event without its import: its source and its ID
// there.
var ErrNotImported = errors.New("an imported event needs its source and its ID there")

// SaveImport writes the trips and charges imported from another application for the
// vehicle, in one transaction (ADR 0030). Each event names its import (core.Import):
// an event of the same source and ID replaces the stored one, which keeps its id and
// its track. Only the events that start before the vehicle's first snapshot are shown,
// so that none overlaps a derived one: the trips that start at or after it are written
// as completing the derived trips they match (ADR 0057), the charges left out and
// counted as skipped. Times are each event's Start.After and End.Before, exact.
//
// A snapshot written meanwhile by the collector is not waited for: it reads the
// present, and an import the past.
func (s *Store) SaveImport(ctx context.Context, accountID, vehicleID string, trips []importer.ImportedTrip, charges []core.Charge) (importer.Result, error) {
	var res importer.Result
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		res, err = saveImport(ctx, tx, accountID, vehicleID, trips, charges)
		return err
	})
	return res, err
}

func saveImport(ctx context.Context, tx pgx.Tx, accountID, vehicleID string, trips []importer.ImportedTrip, charges []core.Charge) (importer.Result, error) {
	var res importer.Result
	err := func() error {
		err := tx.QueryRow(ctx, `SELECT coalesce((SELECT min(fetched_at) FROM snapshots WHERE vehicle_id = $1), now())`,
			vehicleID).Scan(&res.Cutoff)
		if err != nil {
			return fmt.Errorf("cutoff: %w", err)
		}
		res.Cutoff = res.Cutoff.UTC()
		for _, it := range trips {
			t := it.Trip
			if !t.Import.OK {
				return ErrNotImported
			}
			completing := !t.Start.After.Before(res.Cutoff)
			from, to := latLon(t.From), latLon(t.To)
			kwh, source := capacityColumns(t.Capacity)
			imp := t.Import.V
			var id string
			err := tx.QueryRow(ctx, `
				INSERT INTO imported_trips (account_id, vehicle_id, source, source_id, started_at, ended_at,
					distance_km, start_odometer_km, end_odometer_km, start_soc, end_soc, energy_kwh,
					capacity_kwh, capacity_source, start_lat, start_lon, end_lat, end_lon, start_address, end_address,
					start_range_km, end_range_km, outside_temp_c, completing, selected_archive)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
					$21, $22, $23, $24, $25)
				ON CONFLICT (vehicle_id, source, source_id) DO UPDATE SET imported_at = now(),
					started_at = EXCLUDED.started_at, ended_at = EXCLUDED.ended_at,
					distance_km = EXCLUDED.distance_km, start_odometer_km = EXCLUDED.start_odometer_km,
					end_odometer_km = EXCLUDED.end_odometer_km, start_soc = EXCLUDED.start_soc, end_soc = EXCLUDED.end_soc,
					energy_kwh = EXCLUDED.energy_kwh, capacity_kwh = EXCLUDED.capacity_kwh,
					capacity_source = EXCLUDED.capacity_source, start_lat = EXCLUDED.start_lat,
					start_lon = EXCLUDED.start_lon, end_lat = EXCLUDED.end_lat, end_lon = EXCLUDED.end_lon,
					start_address = EXCLUDED.start_address, end_address = EXCLUDED.end_address,
					start_range_km = EXCLUDED.start_range_km, end_range_km = EXCLUDED.end_range_km,
					outside_temp_c = EXCLUDED.outside_temp_c, completing = EXCLUDED.completing,
					-- Re-selecting the same drive keeps a previous full export's evidence.
					selected_archive = EXCLUDED.selected_archive AND (imported_trips.selected_archive
						OR imported_trips.started_at <> EXCLUDED.started_at OR imported_trips.ended_at <> EXCLUDED.ended_at
						OR imported_trips.distance_km IS DISTINCT FROM EXCLUDED.distance_km)
				RETURNING id`,
				accountID, vehicleID, imp.Source, imp.SourceID, t.Start.After, t.End.Before,
				opt(t.DistanceKm), opt(t.StartOdometerKm), opt(t.EndOdometerKm), opt(t.StartSoC), opt(t.EndSoC),
				opt(t.EnergyKWh), kwh, source, from[0], from[1], to[0], to[1],
				nonEmpty(imp.StartAddress), nonEmpty(imp.EndAddress),
				opt(t.StartRangeKm), opt(t.EndRangeKm), opt(t.OutsideTempC), completing, it.Selected).Scan(&id)
			if err != nil {
				return fmt.Errorf("imported trip: %w", err)
			}
			if it.Track != nil {
				_, err := tx.Exec(ctx, `
					INSERT INTO imported_tracks (account_id, trip_id, track) VALUES ($1, $2, $3)
					ON CONFLICT (trip_id) DO UPDATE SET track = EXCLUDED.track`, accountID, id, it.Track)
				if err != nil {
					return fmt.Errorf("imported track: %w", err)
				}
			}
			if completing {
				res.Completing++
			} else {
				res.Saved++
			}
		}
		for _, c := range charges {
			if !c.Import.OK {
				return ErrNotImported
			}
			if !c.Start.After.Before(res.Cutoff) {
				res.Skipped++
				continue
			}
			if err := insertImportedCharge(ctx, tx, accountID, vehicleID, c); err != nil {
				return err
			}
			res.Saved++
		}
		return nil
	}()
	return res, err
}

// insertImportedCharge writes the imported charge c, replacing the one of the same
// source and ID, which keeps its id.
func insertImportedCharge(ctx context.Context, tx pgx.Tx, accountID, vehicleID string, c core.Charge) error {
	pos := latLon(c.Position)
	kwh, source := capacityColumns(c.Capacity)
	imp := c.Import.V
	var costMinor *int64
	var currency *string
	if p := c.PaidCost; p.OK {
		costMinor, currency = &p.V.Minor, &p.V.Currency
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO imported_charges (account_id, vehicle_id, source, source_id, started_at, ended_at,
			charge_type, start_soc, end_soc, energy_kwh, energy_soc_kwh, capacity_kwh, capacity_source,
			average_power_kw, cost_minor, cost_currency, lat, lon, address,
			start_range_km, end_range_km, end_usable_soc, energy_measured_kwh, max_current_a, phases,
			outside_temp_c, odometer_km, energy_grid_kwh)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19,
			$20, $21, $22, $23, $24, $25, $26, $27, $28)
		ON CONFLICT (vehicle_id, source, source_id) DO UPDATE SET imported_at = now(),
			started_at = EXCLUDED.started_at, ended_at = EXCLUDED.ended_at, charge_type = EXCLUDED.charge_type,
			start_soc = EXCLUDED.start_soc, end_soc = EXCLUDED.end_soc, energy_kwh = EXCLUDED.energy_kwh,
			energy_soc_kwh = EXCLUDED.energy_soc_kwh, capacity_kwh = EXCLUDED.capacity_kwh,
			capacity_source = EXCLUDED.capacity_source, average_power_kw = EXCLUDED.average_power_kw,
			cost_minor = EXCLUDED.cost_minor, cost_currency = EXCLUDED.cost_currency,
			lat = EXCLUDED.lat, lon = EXCLUDED.lon, address = EXCLUDED.address,
			start_range_km = EXCLUDED.start_range_km, end_range_km = EXCLUDED.end_range_km,
			end_usable_soc = EXCLUDED.end_usable_soc, energy_measured_kwh = EXCLUDED.energy_measured_kwh,
			max_current_a = EXCLUDED.max_current_a, phases = EXCLUDED.phases,
			outside_temp_c = EXCLUDED.outside_temp_c, odometer_km = EXCLUDED.odometer_km,
			energy_grid_kwh = EXCLUDED.energy_grid_kwh`,
		accountID, vehicleID, imp.Source, imp.SourceID, c.Start.After, c.End.Before,
		opt(c.Type), opt(c.StartSoC), opt(c.EndSoC), opt(c.EnergyPowerKWh), opt(c.EnergySoCKWh), kwh, source,
		opt(c.AveragePowerKW), costMinor, currency, pos[0], pos[1], nonEmpty(imp.StartAddress),
		opt(c.StartRangeKm), opt(c.EndRangeKm), opt(c.EndUsableSoC), opt(c.EnergyMeasuredKWh),
		opt(c.MaxCurrentA), opt(c.Phases), opt(c.OutsideTempC), opt(c.OdometerKm), opt(c.EnergyGridKWh))
	if err != nil {
		return fmt.Errorf("imported charge: %w", err)
	}
	return nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Imports implements api.Imports.
func (s *Store) Imports(ctx context.Context, accountID, vehicleID string) ([]api.Import, error) {
	var out []api.Import
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT source, count(*) FILTER (WHERE trip AND NOT completing), count(*) FILTER (WHERE NOT trip),
				count(*) FILTER (WHERE completing), min(started_at), max(started_at), max(imported_at)
			FROM (SELECT source, started_at, imported_at, true AS trip, completing FROM imported_trips WHERE vehicle_id = $1
				UNION ALL
				SELECT source, started_at, imported_at, false, false FROM imported_charges WHERE vehicle_id = $1) i
			GROUP BY source ORDER BY source`, vehicleID)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by readInAccount
		}
		var i api.Import
		_, err = pgx.ForEachRow(rows, []any{&i.Source, &i.Trips, &i.Charges, &i.Completing, &i.StartedFrom, &i.StartedTo, &i.LastImportedAt}, func() error {
			i.StartedFrom, i.StartedTo, i.LastImportedAt = i.StartedFrom.UTC(), i.StartedTo.UTC(), i.LastImportedAt.UTC()
			out = append(out, i)
			return nil
		})
		return err //nolint:wrapcheck // wrapped by readInAccount
	})
	return out, err
}

// DeleteImport implements api.Imports. The tracks go with their trips.
func (s *Store) DeleteImport(ctx context.Context, accountID, vehicleID, source string) (bool, error) {
	var n int64
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		for _, table := range []string{"imported_trips", "imported_charges"} {
			tag, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE vehicle_id = $1 AND source = $2", vehicleID, source)
			if err != nil {
				return fmt.Errorf("delete %s: %w", table, err)
			}
			n += tag.RowsAffected()
		}
		return nil
	})
	return n > 0, err
}
