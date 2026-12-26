package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/core"
	"runsten/internal/derive"
)

// DerivationCursor implements derive.Store.
func (s *Store) DerivationCursor(ctx context.Context, accountID, vehicleID string) (core.Cursor, error) {
	var c core.Cursor
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT settled_at, replay_from FROM derivation_cursors WHERE vehicle_id = $1",
			vehicleID).Scan(&c.Settled, &c.From)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	c.Settled, c.From = c.Settled.UTC(), c.From.UTC()
	return c, err
}

// SnapshotsSince implements derive.Store.
func (s *Store) SnapshotsSince(ctx context.Context, accountID, vehicleID string, from time.Time, kinds []core.Kind) ([]derive.Snapshot, error) {
	sources, endpoints := kindColumns(kinds)
	var out []derive.Snapshot
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT source, endpoint, fetched_at, checked_at, payload FROM snapshots
			WHERE vehicle_id = $1 AND (source, endpoint) IN (SELECT * FROM unnest($3::text[], $4::text[]))
				AND fetched_at > $2
			UNION ALL
			(SELECT DISTINCT ON (source, endpoint) source, endpoint, fetched_at, checked_at, payload FROM snapshots
			 WHERE vehicle_id = $1 AND (source, endpoint) IN (SELECT * FROM unnest($3::text[], $4::text[]))
				AND fetched_at <= $2
			 ORDER BY source, endpoint, fetched_at DESC)
			ORDER BY fetched_at, source, endpoint`, vehicleID, from, sources, endpoints)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		out, err = scanSnapshots(rows)
		return err
	})
	return out, err
}

// SnapshotsBetween implements derive.Store. A response's records follow each other, so
// those read within [from, to] are the ones fetched in (from, to] and the latest fetched
// at or before from, when it was read again at from or later: both halves walk the
// primary key, never the vehicle's whole history.
func (s *Store) SnapshotsBetween(ctx context.Context, accountID, vehicleID string, from, to time.Time, kinds []core.Kind, limit int) ([]derive.Snapshot, error) {
	sources, endpoints := kindColumns(kinds)
	var out []derive.Snapshot
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT source, endpoint, fetched_at, checked_at, payload FROM (
				(SELECT DISTINCT ON (source, endpoint) source, endpoint, fetched_at, checked_at, payload FROM snapshots
				 WHERE vehicle_id = $1 AND (source, endpoint) IN (SELECT * FROM unnest($4::text[], $5::text[]))
					AND fetched_at <= $2
				 ORDER BY source, endpoint, fetched_at DESC)
				UNION ALL
				SELECT source, endpoint, fetched_at, checked_at, payload FROM snapshots
				WHERE vehicle_id = $1 AND (source, endpoint) IN (SELECT * FROM unnest($4::text[], $5::text[]))
					AND fetched_at > $2 AND fetched_at <= $3
			) s
			WHERE checked_at >= $2
			ORDER BY fetched_at, source, endpoint
			LIMIT $6`, vehicleID, from, to, sources, endpoints, limit)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		out, err = scanSnapshots(rows)
		return err
	})
	return out, err
}

// SnapshotsIn implements derive.Store: one lookup of each kind per interval, on the
// primary key.
func (s *Store) SnapshotsIn(ctx context.Context, accountID, vehicleID string, kinds []core.Kind, intervals []core.Interval) ([][]derive.Snapshot, error) {
	sources, endpoints := kindColumns(kinds)
	from, to := make([]time.Time, len(intervals)), make([]time.Time, len(intervals))
	for i, iv := range intervals {
		from[i], to[i] = iv.From, iv.To
	}
	out := make([][]derive.Snapshot, len(intervals))
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT i.n, s.source, s.endpoint, s.fetched_at, s.checked_at, s.payload
			FROM unnest($2::timestamptz[], $3::timestamptz[]) WITH ORDINALITY AS i(f, t, n)
			CROSS JOIN unnest($4::text[], $5::text[]) AS k(source, endpoint)
			CROSS JOIN LATERAL (
				SELECT source, endpoint, fetched_at, checked_at, payload FROM snapshots
				WHERE vehicle_id = $1 AND source = k.source AND endpoint = k.endpoint AND fetched_at < i.t
				ORDER BY fetched_at DESC LIMIT 1) s
			WHERE s.checked_at >= i.f
			ORDER BY i.n, s.fetched_at, s.source, s.endpoint`, vehicleID, from, to, sources, endpoints)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		var n int
		var sn derive.Snapshot
		_, err = pgx.ForEachRow(rows, []any{&n, &sn.Kind.Source, &sn.Kind.Endpoint, &sn.FetchedAt, &sn.CheckedAt, &sn.Payload}, func() error {
			out[n-1] = append(out[n-1], derive.Snapshot{
				Kind: sn.Kind, FetchedAt: sn.FetchedAt.UTC(), CheckedAt: sn.CheckedAt.UTC(),
				Payload: append([]byte(nil), sn.Payload...),
			})
			return nil
		})
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	return out, err
}

// SnapshotsWithin implements derive.Store: within each interval, the first response of
// each kind fetched in each step from its start, on the primary key.
func (s *Store) SnapshotsWithin(ctx context.Context, accountID, vehicleID string, kinds []core.Kind, intervals []core.Interval, step time.Duration, limit int) ([]derive.Snapshot, error) {
	sources, endpoints := kindColumns(kinds)
	from, to := make([]time.Time, len(intervals)), make([]time.Time, len(intervals))
	for i, iv := range intervals {
		from[i], to[i] = iv.From, iv.To
	}
	var out []derive.Snapshot
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT source, endpoint, fetched_at, checked_at, payload FROM (
				SELECT DISTINCT ON (i.n, s.source, s.endpoint, floor(extract(epoch FROM s.fetched_at - i.f) / $6))
					s.source, s.endpoint, s.fetched_at, s.checked_at, s.payload
				FROM unnest($2::timestamptz[], $3::timestamptz[]) WITH ORDINALITY AS i(f, t, n)
				CROSS JOIN unnest($4::text[], $5::text[]) AS k(source, endpoint)
				JOIN snapshots s ON s.vehicle_id = $1 AND s.source = k.source AND s.endpoint = k.endpoint
					AND s.fetched_at > i.f AND s.fetched_at <= i.t
				ORDER BY i.n, s.source, s.endpoint, floor(extract(epoch FROM s.fetched_at - i.f) / $6), s.fetched_at
			) w
			ORDER BY fetched_at, source, endpoint
			LIMIT $7`, vehicleID, from, to, sources, endpoints, max(step, time.Second).Seconds(), limit)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		out, err = scanSnapshots(rows)
		return err
	})
	return out, err
}

// kindColumns splits kinds into their sources and endpoints, for unnest.
func kindColumns(kinds []core.Kind) (sources, endpoints []string) {
	sources, endpoints = make([]string, len(kinds)), make([]string, len(kinds))
	for i, k := range kinds {
		sources[i], endpoints[i] = k.Source, k.Endpoint
	}
	return sources, endpoints
}

func scanSnapshots(rows pgx.Rows) ([]derive.Snapshot, error) {
	var out []derive.Snapshot
	var sn derive.Snapshot
	_, err := pgx.ForEachRow(rows, []any{&sn.Kind.Source, &sn.Kind.Endpoint, &sn.FetchedAt, &sn.CheckedAt, &sn.Payload}, func() error {
		out = append(out, derive.Snapshot{
			Kind: sn.Kind, FetchedAt: sn.FetchedAt.UTC(), CheckedAt: sn.CheckedAt.UTC(),
			Payload: append([]byte(nil), sn.Payload...),
		})
		return nil
	})
	return out, err //nolint:wrapcheck // wrapped by inAccount
}

// SaveChargeSessions implements derive.Store. Of two sessions with the same start, the
// later in sessions wins. The cutoff of the imports is SaveImport's, the vehicle's first
// snapshot, but a session must have ended by it: one still in progress then overlaps the
// charge derived from that snapshot on. Without a snapshot, nothing is imported.
func (s *Store) SaveChargeSessions(ctx context.Context, accountID, vehicleID, source string, sessions []core.ChargeSession,
	capacity core.Value[core.Capacity],
) error {
	if len(sessions) == 0 {
		return nil
	}
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var cutoff *time.Time
		var now time.Time
		err := tx.QueryRow(ctx, `SELECT min(fetched_at), now() FROM snapshots WHERE vehicle_id = $1`, vehicleID).Scan(&cutoff, &now)
		if err != nil {
			return fmt.Errorf("cutoff: %w", err)
		}
		latest := map[time.Time]int{}
		for i, c := range sessions {
			latest[c.Start.UTC()] = i
		}
		for i, c := range sessions {
			if latest[c.Start.UTC()] != i {
				continue
			}
			pos := latLon(c.Position)
			// first: the session was inserted, not updated. xmax is 0 on a row just
			// inserted and the locking transaction's on one updated by ON CONFLICT;
			// RETURNING old would say it too, but only from PostgreSQL 18.
			var first bool
			err := tx.QueryRow(ctx, `
				INSERT INTO charge_sessions (account_id, vehicle_id, source, started_at, ended_at, energy_grid_kwh,
					start_soc, end_soc, lat, lon, odometer_km)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (vehicle_id, source, started_at) DO UPDATE SET ended_at = EXCLUDED.ended_at,
					energy_grid_kwh = EXCLUDED.energy_grid_kwh, start_soc = EXCLUDED.start_soc, end_soc = EXCLUDED.end_soc,
					lat = EXCLUDED.lat, lon = EXCLUDED.lon, odometer_km = EXCLUDED.odometer_km
				RETURNING xmax = 0`,
				accountID, vehicleID, source, c.Start, c.End, opt(c.EnergyGridKWh),
				opt(c.StartSoC), opt(c.EndSoC), pos[0], pos[1], opt(c.OdometerKm)).Scan(&first)
			if err != nil {
				return fmt.Errorf("insert charge session: %w", err)
			}
			if !first || cutoff == nil || c.End.After(*cutoff) {
				continue
			}
			if err := insertImportedCharge(ctx, tx, accountID, vehicleID, c.Imported(source, capacity, now)); err != nil {
				return err
			}
		}
		return nil
	})
}

// SaveDerivation implements derive.Store.
func (s *Store) SaveDerivation(ctx context.Context, accountID, vehicleID string, after time.Time, res core.Result) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		for _, table := range []string{"trips", "charges", "refuels", "software_versions"} {
			if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE vehicle_id = $1 AND detected_at > $2", vehicleID, after); err != nil {
				return fmt.Errorf("delete %s: %w", table, err)
			}
		}
		for _, t := range res.Trips {
			from, to := latLon(t.From), latLon(t.To)
			kwh, source := capacityColumns(t.Capacity)
			fuel := fuelColumns(t.Fuel)
			_, err := tx.Exec(ctx, `
				INSERT INTO trips (account_id, vehicle_id, detected_at, reconstructed,
					started_after, started_before, ended_after, ended_before,
					start_odometer_km, end_odometer_km, distance_km, start_soc, end_soc,
					start_range_km, end_range_km, energy_kwh, start_lat, start_lon, end_lat, end_lon,
					trip_meter_km, consumption_kwh_per_100km, capacity_kwh, capacity_source, sources, outside_temp_c,
					fuel_l, fuel_error_l)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26,
					$27, $28)`,
				accountID, vehicleID, t.DetectedAt, t.Reconstructed,
				t.Start.After, t.Start.Before, t.End.After, t.End.Before,
				opt(t.StartOdometerKm), opt(t.EndOdometerKm), opt(t.DistanceKm), opt(t.StartSoC), opt(t.EndSoC),
				opt(t.StartRangeKm), opt(t.EndRangeKm), opt(t.EnergyKWh), from[0], from[1], to[0], to[1],
				opt(t.TripMeterKm), opt(t.ConsumptionKWhPer100km), kwh, source, t.Sources, opt(t.OutsideTempC),
				fuel[0], fuel[1])
			if err != nil {
				return fmt.Errorf("insert trip: %w", err)
			}
		}
		for _, c := range res.Charges {
			pos := latLon(c.Position)
			kwh, source := capacityColumns(c.Capacity)
			span0, span1, spanKWh, gapS, durS := spanColumns(c.Span)
			_, err := tx.Exec(ctx, `
				INSERT INTO charges (account_id, vehicle_id, detected_at, reconstructed,
					started_after, started_before, ended_after, ended_before, charge_type,
					start_soc, end_soc, target_soc, energy_soc_kwh, energy_power_kwh, lat, lon,
					capacity_kwh, capacity_source, span_start_soc, span_end_soc, span_energy_kwh,
					span_max_gap_s, span_duration_s, odometer_km, sources, energy_measured_kwh,
					start_range_km, end_range_km, end_usable_soc, max_current_a, phases, outside_temp_c)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26,
					$27, $28, $29, $30, $31, $32)`,
				accountID, vehicleID, c.DetectedAt, c.Reconstructed,
				c.Start.After, c.Start.Before, c.End.After, c.End.Before, opt(c.Type),
				opt(c.StartSoC), opt(c.EndSoC), opt(c.TargetSoC), opt(c.EnergySoCKWh), opt(c.EnergyPowerKWh), pos[0], pos[1],
				kwh, source, span0, span1, spanKWh, gapS, durS, opt(c.OdometerKm), c.Sources, opt(c.EnergyMeasuredKWh),
				opt(c.StartRangeKm), opt(c.EndRangeKm), opt(c.EndUsableSoC), opt(c.MaxCurrentA), opt(c.Phases),
				opt(c.OutsideTempC))
			if err != nil {
				return fmt.Errorf("insert charge: %w", err)
			}
		}
		for _, r := range res.Refuels {
			if err := insertRefuel(ctx, tx, accountID, vehicleID, r); err != nil {
				return err
			}
		}
		for _, v := range res.Versions {
			_, err := tx.Exec(ctx, `
				INSERT INTO software_versions (account_id, vehicle_id, detected_at, version, installed_after,
					install_started_after, install_started_before)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`, accountID, vehicleID, v.DetectedAt, v.Version,
				nullTime(v.Installed.After), nullTime(v.InstallStarted.After), nullTime(v.InstallStarted.Before))
			if err != nil {
				return fmt.Errorf("insert software version: %w", err)
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO derivation_cursors (account_id, vehicle_id, settled_at, replay_from) VALUES ($1, $2, $3, $4)
			ON CONFLICT (vehicle_id) DO UPDATE SET settled_at = EXCLUDED.settled_at, replay_from = EXCLUDED.replay_from`,
			accountID, vehicleID, res.Cursor.Settled, res.Cursor.From)
		if err != nil {
			return fmt.Errorf("cursor: %w", err)
		}
		return nil
	})
}

// ListSoftwareVersions implements api.Reader: the versions of the vehicle's software,
// newest first, that may have been installed within the query's period, after its
// cursor.
func (s *Store) ListSoftwareVersions(ctx context.Context, accountID, vehicleID string, q api.EventQuery) ([]core.SoftwareVersion, error) {
	where, args := "vehicle_id = $1", []any{vehicleID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if !q.From.IsZero() {
		where += " AND detected_at > " + arg(q.From)
	}
	if !q.To.IsZero() {
		where += " AND (installed_after IS NULL OR installed_after < " + arg(q.To) + ")"
	}
	if q.After != nil {
		where += " AND detected_at < " + arg(q.After.DetectedAt)
	}
	where += " ORDER BY detected_at DESC"
	if q.Limit > 0 {
		where += " LIMIT " + arg(q.Limit)
	}
	var out []core.SoftwareVersion
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT detected_at, version, installed_after, install_started_after, install_started_before
			FROM software_versions WHERE `+where, args...)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		var v core.SoftwareVersion
		var after, startAfter, startBefore *time.Time
		_, err = pgx.ForEachRow(rows, []any{&v.DetectedAt, &v.Version, &after, &startAfter, &startBefore}, func() error {
			w := core.SoftwareVersion{DetectedAt: v.DetectedAt.UTC(), Version: v.Version, Installed: core.Bounds{Before: v.DetectedAt.UTC()}}
			if after != nil {
				w.Installed.After = after.UTC()
			}
			if startAfter != nil && startBefore != nil {
				w.InstallStarted = core.Bounds{After: startAfter.UTC(), Before: startBefore.UTC()}
			}
			out = append(out, w)
			return nil
		})
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	return out, err
}

// Trips returns the vehicle's derived trips, oldest first.
func (s *Store) Trips(ctx context.Context, accountID, vehicleID string) ([]core.Trip, error) {
	return s.queryTrips(ctx, accountID, derivedTrips, "vehicle_id = $1 ORDER BY started_after, detected_at", vehicleID)
}

// ListTrips implements api.Reader: derived and imported trips, the derived ones
// completed by the trips imported over the same period (ADR 0057).
func (s *Store) ListTrips(ctx context.Context, accountID, vehicleID string, q api.EventQuery) ([]core.Trip, error) {
	where, args := eventPage(vehicleID, q)
	return s.queryCompletedTrips(ctx, accountID, vehicleID, where, args...)
}

// FindTrip implements api.Reader, like ListTrips.
func (s *Store) FindTrip(ctx context.Context, accountID, vehicleID string, ref api.EventRef) (core.Trip, bool, error) {
	where, args := eventRef(vehicleID, ref)
	trips, err := s.queryCompletedTrips(ctx, accountID, vehicleID, where, args...)
	if err != nil || len(trips) == 0 {
		return core.Trip{}, false, err
	}
	return trips[0], true, nil
}

func (s *Store) queryCompletedTrips(ctx context.Context, accountID, vehicleID, where string, args ...any) ([]core.Trip, error) {
	var out []core.Trip
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		if out, err = scanTrips(ctx, tx, tripEvents, where, args...); err != nil {
			return err
		}
		return completeTrips(ctx, tx, vehicleID, out)
	})
	return out, err
}

// completeTrips sets the Completion of the derived trips that the vehicle's completing
// trips complete, those read over their period.
func completeTrips(ctx context.Context, tx pgx.Tx, vehicleID string, trips []core.Trip) error {
	var from, to time.Time
	for _, t := range trips {
		if t.Import.OK {
			continue
		}
		if from.IsZero() || t.Start.After.Before(from) {
			from = t.Start.After
		}
		if t.End.Before.After(to) {
			to = t.End.Before
		}
	}
	if from.IsZero() {
		return nil
	}
	completing, err := completingTrips(ctx, tx, vehicleID, from, to)
	if err != nil {
		return err
	}
	core.CompleteTrips(trips, completing)
	return nil
}

// completingTrips reads the vehicle's completing trips that may complete a trip within
// [from, to]: those starting within it, give or take core.CompletionSlack.
func completingTrips(ctx context.Context, tx pgx.Tx, vehicleID string, from, to time.Time) ([]core.CompletingTrip, error) {
	rows, err := tx.Query(ctx, `
		SELECT source, source_id, started_at, ended_at, EXISTS (SELECT FROM imported_tracks k WHERE k.trip_id = t.id),
			distance_km, start_soc, end_soc, start_range_km, end_range_km, selected_archive
		FROM imported_trips t
		WHERE vehicle_id = $1 AND completing AND started_at BETWEEN $2 AND $3
		ORDER BY started_at, source, source_id`,
		vehicleID, from.Add(-core.CompletionSlack), to.Add(core.CompletionSlack))
	if err != nil {
		return nil, fmt.Errorf("completing trips: %w", err)
	}
	var out []core.CompletingTrip
	var c core.CompletingTrip
	var km, soc0, soc1, rng0, rng1 *float64
	_, err = pgx.ForEachRow(rows, []any{&c.Source, &c.SourceID, &c.Start, &c.End, &c.Track, &km, &soc0, &soc1, &rng0, &rng1, &c.Selected}, func() error {
		c.Start, c.End = c.Start.UTC(), c.End.UTC()
		c.DistanceKm, c.StartSoC, c.EndSoC = val(km), val(soc0), val(soc1)
		c.StartRangeKm, c.EndRangeKm = val(rng0), val(rng1)
		out = append(out, c)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("completing trips: %w", err)
	}
	return out, nil
}

// TripTrack implements api.Reader: an imported trip's track, or a derived trip's, the
// tracks of one source's trips completing it, end to end (ADR 0057).
func (s *Store) TripTrack(ctx context.Context, accountID, vehicleID string, ref api.EventRef) (api.Track, bool, error) {
	var t api.Track
	found := false
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		if ref.Source == "" {
			var err error
			t, found, err = derivedTrack(ctx, tx, vehicleID, ref)
			return err
		}
		err := tx.QueryRow(ctx, `
			SELECT t.started_at, t.ended_at, k.track -> 'coordinates' FROM imported_trips t JOIN imported_tracks k ON k.trip_id = t.id
			WHERE t.vehicle_id = $1 AND t.source = $2 AND t.source_id = $3 AND NOT t.completing`,
			vehicleID, ref.Source, ref.SourceID).Scan(&t.Dated, &t.EndedAt, &t.Line)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	t.Dated, t.EndedAt = t.Dated.UTC(), t.EndedAt.UTC()
	return t, found, err
}

// derivedTrack is the track of the derived trip ref: those of the trips of one source
// completing it, end to end in the order they started (core.TrackOf); none without one.
func derivedTrack(ctx context.Context, tx pgx.Tx, vehicleID string, ref api.EventRef) (api.Track, bool, error) {
	where, args := eventRef(vehicleID, ref)
	trips, err := scanTrips(ctx, tx, derivedTrips, where, args...)
	if err != nil || len(trips) == 0 {
		return api.Track{}, false, err
	}
	trip := trips[0]
	completing, err := completingTrips(ctx, tx, vehicleID, trip.Start.After, trip.End.Before)
	if err != nil {
		return api.Track{}, false, err
	}
	t := api.Track{Dated: trip.Dated(), EndedAt: trip.End.Before}
	for _, c := range core.TrackOf(trip, completing) {
		var line [][2]float64
		err := tx.QueryRow(ctx, `
			SELECT k.track -> 'coordinates' FROM imported_trips t JOIN imported_tracks k ON k.trip_id = t.id
			WHERE t.vehicle_id = $1 AND t.source = $2 AND t.source_id = $3`,
			vehicleID, c.Source, c.SourceID).Scan(&line)
		if err != nil {
			return api.Track{}, false, fmt.Errorf("completing track: %w", err)
		}
		t.Line = append(t.Line, line...)
	}
	return t, len(t.Line) > 0, nil
}

// Charges returns the vehicle's derived charges, oldest first.
func (s *Store) Charges(ctx context.Context, accountID, vehicleID string) ([]core.Charge, error) {
	return s.queryCharges(ctx, accountID, "vehicle_id = $1 ORDER BY started_after, detected_at", vehicleID)
}

// ListCharges implements api.Reader: a page of charges, derived and imported, with what
// their costs depend on, from one snapshot.
func (s *Store) ListCharges(ctx context.Context, accountID, vehicleID string, q api.EventQuery) (api.PricedCharges, error) {
	var out api.PricedCharges
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		charges, err := chargePage(ctx, tx, vehicleID, q)
		if err != nil {
			return err
		}
		out, err = priced(ctx, tx, vehicleID, charges)
		return err
	})
	return out, err
}

// chargeBatch is how many charges chargePage reads at a time.
const chargeBatch = 200

// chargePage reads the query's page of charges. A charge's place is computed from its
// position (core.PlaceOf), which SQL does not know: those of a place are kept from
// batches read in the page's order, until the page is full or the period read.
func chargePage(ctx context.Context, tx pgx.Tx, vehicleID string, q api.EventQuery) ([]core.Charge, error) {
	if q.Place == (core.ChargesAt{}) {
		where, args := eventPage(vehicleID, q)
		return scanChargesOf(ctx, tx, chargeEvents, where, args...)
	}
	places, err := queryPlaces(ctx, tx, "TRUE")
	if err != nil {
		return nil, err
	}
	batch := q
	if q.Limit > 0 {
		batch.Limit = max(q.Limit, chargeBatch)
	}
	var out []core.Charge
	for {
		where, args := eventPage(vehicleID, batch)
		read, err := scanChargesOf(ctx, tx, chargeEvents, where, args...)
		if err != nil {
			return nil, err
		}
		for _, c := range read {
			if q.Place.Keeps(c, places) {
				out = append(out, c)
			}
			if q.Limit > 0 && len(out) == q.Limit {
				return out, nil
			}
		}
		if batch.Limit == 0 || len(read) < batch.Limit {
			return out, nil
		}
		last := read[len(read)-1]
		batch.After = &api.EventKey{Dated: last.Dated(), DetectedAt: last.DetectedAt}
		if last.Import.OK {
			batch.After.Import = importKey(last.Import.V.Source, last.Import.V.SourceID)
		}
	}
}

// FindCharge implements api.Reader, like ListCharges.
func (s *Store) FindCharge(ctx context.Context, accountID, vehicleID string, ref api.EventRef) (api.PricedCharges, bool, error) {
	where, args := eventRef(vehicleID, ref)
	var out api.PricedCharges
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		charges, err := scanChargesOf(ctx, tx, chargeEvents, where, args...)
		if err != nil || len(charges) == 0 {
			return err
		}
		out, err = priced(ctx, tx, vehicleID, charges)
		return err
	})
	return out, len(out.Charges) > 0, err
}

// eventRef returns the WHERE clause of an event: a derived one by its detection time, an
// imported one by its source and its ID there.
func eventRef(vehicleID string, ref api.EventRef) (string, []any) {
	if ref.Source != "" {
		return "vehicle_id = $1 AND import_key = $2", []any{vehicleID, importKey(ref.Source, ref.SourceID)}
	}
	return "vehicle_id = $1 AND detected_at = $2 AND import_key = ''", []any{vehicleID, ref.DetectedAt}
}

// importKey is what tells the imported events apart, as the API's IDs do.
func importKey(source, sourceID string) string { return source + ":" + sourceID }

// periodEvents keeps the events that started (started_after) in [$2, $3), and the
// latest one that started before $2: the sequence the parked intervals run along, in the
// order the events ran. $2 is periodStart's.
func periodEvents(relation string) string {
	return `vehicle_id = $1 AND started_after < $3 AND (started_after >= $2 OR (started_after, detected_at, import_key) = (
		SELECT started_after, detected_at, import_key FROM ` + relation + ` WHERE vehicle_id = $1 AND started_after < $2
		ORDER BY started_after DESC, detected_at DESC, import_key DESC LIMIT 1))
	ORDER BY started_after, detected_at, import_key`
}

// periodStart is where the sequence of the events of [from, to) starts: from, or the
// earliest started_after of the events dated in it (core.Dated: their started_before),
// of either kind, when one may have started before from. Summarize counts the events
// dated in the period, and each parked interval where the event that ends it is dated:
// it needs every event that ran from the first of them, and the one before (a trip the
// odometer revealed late is dated after a charge seen meanwhile, but ran before it).
const periodStart = `SELECT LEAST($2::timestamptz,
	(SELECT min(started_after) FROM ` + tripEvents + ` WHERE vehicle_id = $1 AND started_before >= $2 AND started_before < $3),
	(SELECT min(started_after) FROM ` + chargeEvents + ` WHERE vehicle_id = $1 AND started_before >= $2 AND started_before < $3))`

// A full history has no preceding event. Range medians do not depend on trip
// order, but keep the charge order used by PeriodEvents for ties and exclusions.
const rangeTrips = `SELECT started_after, start_soc, start_range_km FROM ` + tripEvents + `
 WHERE vehicle_id = $1 AND started_after < $2 AND start_soc IS NOT NULL AND start_range_km IS NOT NULL`

const batteryCharges = `vehicle_id = $1 AND started_after < $2 ORDER BY started_after, detected_at, import_key`

func scanTripRanges(ctx context.Context, tx pgx.Tx, vehicleID string, to time.Time) ([]core.TripRange, error) {
	rows, err := tx.Query(ctx, rangeTrips, vehicleID, to)
	if err != nil {
		return nil, fmt.Errorf("trip ranges: %w", err)
	}
	defer rows.Close()
	var out []core.TripRange
	var r core.TripRange
	for rows.Next() {
		if err := rows.Scan(&r.At, &r.SoC, &r.Km); err != nil {
			return nil, fmt.Errorf("trip range: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading trip ranges: %w", err)
	}
	return out, nil
}

// BatteryHistory implements api.Reader without reading parked intervals or orphan costs.
func (s *Store) BatteryHistory(ctx context.Context, accountID, vehicleID string, to time.Time) ([]core.TripRange, api.PricedCharges, error) {
	var ranges []core.TripRange
	var p api.PricedCharges
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		ranges, err = scanTripRanges(ctx, tx, vehicleID, to)
		if err != nil {
			return err
		}
		charges, err := scanChargesOf(ctx, tx, chargeEvents, batteryCharges, vehicleID, to)
		if err != nil {
			return err
		}
		p, err = priced(ctx, tx, vehicleID, charges)
		return err
	})
	return ranges, p, err
}

// PeriodEvents implements api.Reader, derived and imported events. The events, the
// costs' and the orphans are read from one snapshot, so that a derivation saved
// meanwhile cannot show half of its events, nor an entered cost both orphaned and taken.
func (s *Store) PeriodEvents(ctx context.Context, accountID, vehicleID string, from, to time.Time) (api.Period, error) {
	var out api.Period
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var start time.Time
		if err := tx.QueryRow(ctx, periodStart, vehicleID, from, to).Scan(&start); err != nil {
			return fmt.Errorf("period's start: %w", err)
		}
		var err error
		if out.Trips, err = scanTrips(ctx, tx, tripEvents, periodEvents(tripEvents), vehicleID, start, to); err != nil {
			return err
		}
		charges, err := scanChargesOf(ctx, tx, chargeEvents, periodEvents(chargeEvents), vehicleID, start, to)
		if err != nil {
			return err
		}
		if out.PricedCharges, err = priced(ctx, tx, vehicleID, charges); err != nil {
			return err
		}
		rows, err := scanEntered(ctx, tx, "vehicle_id = $1 ORDER BY window_after DESC, charge_detected_at DESC, id", vehicleID)
		if err != nil {
			return err
		}
		orphans, err := orphansOf(ctx, tx, rows)
		out.Orphans = costsOf(orphans)
		return err
	})
	return out, err
}

// eventPage returns the WHERE clause, order and limit of a page of events, newest first
// by the instant that dates them (core.Dated: started_before); without a limit, every
// event. From and To keep the events that may overlap the period, whatever their date,
// and those dated in it: a reconstructed event dated at From ended then.
func eventPage(vehicleID string, q api.EventQuery) (string, []any) {
	where, args := "vehicle_id = $1", []any{vehicleID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if !q.From.IsZero() {
		from := arg(q.From)
		where += " AND (ended_before > " + from + " OR started_before >= " + from + ")"
	}
	if !q.To.IsZero() {
		where += " AND started_after < " + arg(q.To)
	}
	if k := q.After; k != nil {
		where += " AND (started_before, detected_at, import_key) < (" + arg(k.Dated) + ", " + arg(k.DetectedAt) + ", " + arg(k.Import) + ")"
	}
	// Not in the return statement: the order between arg's append and reading args
	// there is unspecified.
	where += " ORDER BY started_before DESC, detected_at DESC, import_key DESC"
	if q.Limit > 0 {
		where += " LIMIT " + arg(q.Limit)
	}
	return where, args
}

// The trips as one relation, named trips. An imported trip's bounds are its exact times,
// its detected_at the time of its import, and its import_key (empty for a derived one)
// tells it apart: two sources may start a trip at the same time.
const (
	derivedTripColumns = `vehicle_id, detected_at, '' AS import_key, reconstructed,
		started_after, started_before, ended_after, ended_before,
		start_odometer_km, end_odometer_km, distance_km, start_soc, end_soc,
		start_range_km, end_range_km, energy_kwh, start_lat, start_lon, end_lat, end_lon,
		trip_meter_km, consumption_kwh_per_100km, capacity_kwh, capacity_source, sources, outside_temp_c,
		fuel_l, fuel_error_l,
		NULL::text AS source, NULL::text AS source_id, NULL::text AS start_address, NULL::text AS end_address
		FROM trips`
	importedTripColumns = `vehicle_id, imported_at, source || ':' || source_id, false,
		started_at, started_at, ended_at, ended_at,
		start_odometer_km, end_odometer_km, distance_km, start_soc, end_soc,
		start_range_km, end_range_km, energy_kwh, start_lat, start_lon, end_lat, end_lon,
		NULL, NULL, capacity_kwh, capacity_source, ARRAY[source], outside_temp_c,
		NULL, NULL,
		source, source_id, start_address, end_address
		FROM imported_trips WHERE NOT completing`
	derivedTrips = `(SELECT ` + derivedTripColumns + `) trips`
	tripEvents   = `(SELECT ` + derivedTripColumns + ` UNION ALL SELECT ` + importedTripColumns + `) trips`
)

// The charges, as the trips. An imported charge's energy is a measured flow, its
// energy_power_kwh.
const (
	derivedChargeColumns = `vehicle_id, detected_at, '' AS import_key, reconstructed,
		started_after, started_before, ended_after, ended_before,
		charge_type, start_soc, end_soc, target_soc, energy_soc_kwh, energy_power_kwh, lat, lon,
		capacity_kwh, capacity_source, span_start_soc, span_end_soc, span_energy_kwh,
		span_max_gap_s, span_duration_s, odometer_km, sources, energy_measured_kwh,
		start_range_km, end_range_km, end_usable_soc, max_current_a, phases, outside_temp_c,
		NULL::text AS source, NULL::text AS source_id, NULL::text AS address,
		NULL::double precision AS average_power_kw, NULL::bigint AS cost_minor, NULL::text AS cost_currency,
		sessions.energy_grid_kwh, sessions.window_matches, sessions.soc_matches
		FROM charges CROSS JOIN LATERAL (
			SELECT CASE WHEN count(s.energy_grid_kwh) = count(*) THEN sum(s.energy_grid_kwh) END AS energy_grid_kwh,
				coalesce(min(s.started_at) BETWEEN charges.started_after AND charges.started_before
					AND max(s.ended_at) BETWEEN charges.ended_after AND charges.ended_before, false) AS window_matches,
				coalesce((array_agg(s.start_soc ORDER BY s.started_at, s.source))[1] = charges.start_soc
					AND (array_agg(s.end_soc ORDER BY s.ended_at DESC, s.started_at DESC, s.source))[1] = charges.end_soc,
					false) AS soc_matches
			FROM charge_sessions s
			WHERE s.vehicle_id = charges.vehicle_id AND s.started_at <= charges.ended_before AND s.ended_at >= charges.started_after
			AND s.started_at + (s.ended_at - s.started_at) / 2 BETWEEN charges.started_after AND charges.ended_before
		) sessions`
	importedChargeColumns = `vehicle_id, imported_at, source || ':' || source_id, false,
		started_at, started_at, ended_at, ended_at,
		charge_type, start_soc, end_soc, NULL, energy_soc_kwh, energy_kwh, lat, lon,
		capacity_kwh, capacity_source, NULL, NULL, NULL,
		NULL, NULL, odometer_km, ARRAY[source], energy_measured_kwh,
		start_range_km, end_range_km, end_usable_soc, max_current_a, phases, outside_temp_c,
		source, source_id, address, average_power_kw, cost_minor, cost_currency, energy_grid_kwh, energy_grid_kwh IS NOT NULL AS window_matches,
		start_soc IS NOT NULL AND end_soc IS NOT NULL AS soc_matches
		FROM imported_charges`
	derivedCharges = `(SELECT ` + derivedChargeColumns + `) charges`
	chargeEvents   = `(SELECT ` + derivedChargeColumns + ` UNION ALL SELECT ` + importedChargeColumns + `) charges`
)

func (s *Store) queryTrips(ctx context.Context, accountID, relation, where string, args ...any) ([]core.Trip, error) {
	var out []core.Trip
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		out, err = scanTrips(ctx, tx, relation, where, args...)
		return err
	})
	return out, err
}

func scanTrips(ctx context.Context, tx pgx.Tx, relation, where string, args ...any) ([]core.Trip, error) {
	rows, err := tx.Query(ctx, `
		SELECT detected_at, reconstructed, started_after, started_before, ended_after, ended_before,
			start_odometer_km, end_odometer_km, distance_km, start_soc, end_soc,
			start_range_km, end_range_km, energy_kwh, start_lat, start_lon, end_lat, end_lon,
			trip_meter_km, consumption_kwh_per_100km, capacity_kwh, capacity_source, sources,
			outside_temp_c, fuel_l, fuel_error_l, source, source_id, start_address, end_address
		FROM `+relation+` WHERE `+where, args...)
	if err != nil {
		return nil, err //nolint:wrapcheck // wrapped by inAccount
	}
	var out []core.Trip
	var t core.Trip
	var odo0, odo1, dist, soc0, soc1, rng0, rng1, kwh, lat0, lon0, lat1, lon1, meter, cons, capKWh, outside, fuelL, fuelErr *float64
	var capSource, source, sourceID, addr0, addr1 *string
	var sources []string
	_, err = pgx.ForEachRow(rows, []any{
		&t.DetectedAt, &t.Reconstructed, &t.Start.After, &t.Start.Before, &t.End.After, &t.End.Before,
		&odo0, &odo1, &dist, &soc0, &soc1, &rng0, &rng1, &kwh, &lat0, &lon0, &lat1, &lon1, &meter, &cons, &capKWh, &capSource,
		&sources, &outside, &fuelL, &fuelErr, &source, &sourceID, &addr0, &addr1,
	}, func() error {
		out = append(out, core.Trip{
			DetectedAt: t.DetectedAt.UTC(), Reconstructed: t.Reconstructed,
			Start:           core.Bounds{After: t.Start.After.UTC(), Before: t.Start.Before.UTC()},
			End:             core.Bounds{After: t.End.After.UTC(), Before: t.End.Before.UTC()},
			Sources:         slices.Clone(sources),
			Import:          importOf(source, sourceID, t.DetectedAt, addr0, addr1),
			StartOdometerKm: val(odo0), EndOdometerKm: val(odo1), DistanceKm: val(dist),
			StartSoC: val(soc0), EndSoC: val(soc1), StartRangeKm: val(rng0), EndRangeKm: val(rng1),
			EnergyKWh: val(kwh), From: position(lat0, lon0), To: position(lat1, lon1),
			TripMeterKm: val(meter), ConsumptionKWhPer100km: val(cons), Capacity: capacity(capKWh, capSource),
			OutsideTempC: val(outside), Fuel: fuelOf(fuelL, fuelErr),
		})
		return nil
	})
	return out, err //nolint:wrapcheck // wrapped by inAccount
}

func fuelColumns(f core.Value[core.Fuel]) [2]*float64 {
	if !f.OK {
		return [2]*float64{}
	}
	return [2]*float64{&f.V.Litres, &f.V.ErrorL}
}

func fuelOf(litres, errorL *float64) core.Value[core.Fuel] {
	if litres == nil || errorL == nil {
		return core.Value[core.Fuel]{}
	}
	return core.Value[core.Fuel]{V: core.Fuel{Litres: *litres, ErrorL: *errorL}, OK: true}
}

// importOf is what an imported event keeps of its import; nothing for a derived one.
func importOf(source, sourceID *string, importedAt time.Time, addr0, addr1 *string) core.Value[core.Import] {
	if source == nil || sourceID == nil {
		return core.Value[core.Import]{}
	}
	imp := core.Import{Source: *source, SourceID: *sourceID, ImportedAt: importedAt.UTC()}
	if addr0 != nil {
		imp.StartAddress = *addr0
	}
	if addr1 != nil {
		imp.EndAddress = *addr1
	}
	return core.Value[core.Import]{V: imp, OK: true}
}

func (s *Store) queryCharges(ctx context.Context, accountID, where string, args ...any) ([]core.Charge, error) {
	var out []core.Charge
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		out, err = scanCharges(ctx, tx, where, args...)
		return err
	})
	return out, err
}

// scanCharges reads derived charges: those an entered cost may go to.
func scanCharges(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]core.Charge, error) {
	return scanChargesOf(ctx, tx, derivedCharges, where, args...)
}

func scanChargesOf(ctx context.Context, tx pgx.Tx, relation, where string, args ...any) ([]core.Charge, error) {
	charges, _, err := scanVehicleCharges(ctx, tx, relation, where, args...)
	return charges, err
}

func scanVehicleCharges(ctx context.Context, tx pgx.Tx, relation, where string, args ...any) ([]core.Charge, []string, error) {
	rows, err := tx.Query(ctx, `
		SELECT vehicle_id, detected_at, reconstructed, started_after, started_before, ended_after, ended_before,
			charge_type, start_soc, end_soc, target_soc, energy_soc_kwh, energy_power_kwh, lat, lon,
			capacity_kwh, capacity_source, span_start_soc, span_end_soc, span_energy_kwh,
			span_max_gap_s, span_duration_s, odometer_km, sources, energy_measured_kwh,
			start_range_km, end_range_km, end_usable_soc, max_current_a, phases, outside_temp_c,
			source, source_id, address, average_power_kw, cost_minor, cost_currency, energy_grid_kwh, window_matches, soc_matches
		FROM `+relation+` WHERE `+where, args...)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // wrapped by inAccount
	}
	var out []core.Charge
	var vehicles []string
	var vehicle string
	var c core.Charge
	var typ, capSource, source, sourceID, addr, currency *string
	var soc0, soc1, target, esoc, epow, emeas, egrid, range0, range1, usable1, lat, lon, capKWh, span0, span1, spanKWh, gapS, durS, odo, power, current, outside *float64
	var costMinor *int64
	var phases *int
	var sources []string
	_, err = pgx.ForEachRow(rows, []any{
		&vehicle, &c.DetectedAt, &c.Reconstructed, &c.Start.After, &c.Start.Before, &c.End.After, &c.End.Before,
		&typ, &soc0, &soc1, &target, &esoc, &epow, &lat, &lon, &capKWh, &capSource,
		&span0, &span1, &spanKWh, &gapS, &durS, &odo, &sources, &emeas,
		&range0, &range1, &usable1, &current, &phases, &outside,
		&source, &sourceID, &addr, &power, &costMinor, &currency, &egrid, &c.ChargerWindowMatches, &c.ChargerSoCMatches,
	}, func() error {
		ch := core.Charge{
			DetectedAt: c.DetectedAt.UTC(), Reconstructed: c.Reconstructed,
			Start:    core.Bounds{After: c.Start.After.UTC(), Before: c.Start.Before.UTC()},
			End:      core.Bounds{After: c.End.After.UTC(), Before: c.End.Before.UTC()},
			Sources:  slices.Clone(sources),
			Import:   importOf(source, sourceID, c.DetectedAt, addr, nil),
			StartSoC: val(soc0), EndSoC: val(soc1), TargetSoC: val(target),
			StartRangeKm: val(range0), EndRangeKm: val(range1), EndUsableSoC: val(usable1),
			EnergySoCKWh: val(esoc), EnergyPowerKWh: val(epow), EnergyMeasuredKWh: val(emeas), EnergyGridKWh: val(egrid),
			ChargerWindowMatches: c.ChargerWindowMatches, ChargerSoCMatches: c.ChargerSoCMatches,
			Position: position(lat, lon),
			Span:     span(span0, span1, spanKWh, gapS, durS), OdometerKm: val(odo),
			Capacity: capacity(capKWh, capSource), AveragePowerKW: val(power),
			MaxCurrentA: val(current), OutsideTempC: val(outside),
		}
		if phases != nil {
			ch.Phases = core.Value[int]{V: *phases, OK: true}
		}
		if typ != nil {
			ch.Type = core.Value[core.ChargeType]{V: core.ChargeType(*typ), OK: true}
		}
		if costMinor != nil && currency != nil {
			ch.PaidCost = core.Value[core.Amount]{V: core.Amount{Currency: *currency, Minor: *costMinor}, OK: true}
		}
		out = append(out, ch)
		vehicles = append(vehicles, vehicle)
		return nil
	})
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // wrapped by inAccount
	}
	// The places set by hand, which PlaceOf takes over the positions: read with the
	// charges, so that every reader of them, a filter by place included, follows them.
	return out, vehicles, markPlaces(ctx, tx, vehicles, out)
}

// opt maps an absent value to NULL.
func opt[T any](v core.Value[T]) *T {
	if !v.OK {
		return nil
	}
	return &v.V
}

func val(p *float64) core.Value[float64] {
	if p == nil {
		return core.Value[float64]{}
	}
	return core.Value[float64]{V: *p, OK: true}
}

func latLon(p core.Value[core.Position]) [2]*float64 {
	if !p.OK {
		return [2]*float64{}
	}
	return [2]*float64{&p.V.Lat, &p.V.Lon}
}

func position(lat, lon *float64) core.Value[core.Position] {
	if lat == nil || lon == nil {
		return core.Value[core.Position]{}
	}
	return core.Value[core.Position]{V: core.Position{Lat: *lat, Lon: *lon}, OK: true}
}

// capacityColumns maps a capacity to capacity_kwh and capacity_source, both NULL when
// it is unknown.
func capacityColumns(c core.Value[core.Capacity]) (*float64, *string) {
	if !c.OK {
		return nil, nil
	}
	src := string(c.V.Source)
	return &c.V.KWh, &src
}

// spanColumns maps the retained span to its five columns, all NULL when there is none.
func spanColumns(s core.Value[core.PowerSpan]) (start, end, kwh, gap, dur *float64) {
	if !s.OK {
		return nil, nil, nil, nil, nil
	}
	secs, durS := s.V.MaxGap.Seconds(), s.V.Duration.Seconds()
	return &s.V.StartSoC, &s.V.EndSoC, &s.V.EnergyKWh, &secs, &durS
}

// span maps the five span columns back, none when they are all NULL.
func span(start, end, kwh, gap, dur *float64) core.Value[core.PowerSpan] {
	if start == nil || end == nil || kwh == nil || gap == nil || dur == nil {
		return core.Value[core.PowerSpan]{}
	}
	return core.Value[core.PowerSpan]{V: core.PowerSpan{
		StartSoC: *start, EndSoC: *end, EnergyKWh: *kwh,
		MaxGap:   time.Duration(*gap * float64(time.Second)),
		Duration: time.Duration(*dur * float64(time.Second)),
	}, OK: true}
}

func capacity(kwh *float64, source *string) core.Value[core.Capacity] {
	if kwh == nil || source == nil {
		return core.Value[core.Capacity]{}
	}
	return core.Value[core.Capacity]{V: core.Capacity{KWh: *kwh, Source: core.CapacitySource(*source)}, OK: true}
}
