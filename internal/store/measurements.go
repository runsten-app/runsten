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
// include the account, even for an update of an existing key. A correction
// rotates the candidate ID and invalidates the approved window. Retain the
// chosen vehicle to request confirmation. Exact retries leave both intact.
func (s *Store) PutMeasurement(ctx context.Context, account string, m core.ChargingMeasurement) error {
	err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
		if err := lockMeasurement(ctx, tx, account, api.MeasurementWriter(ctx), m.MeasurementKey, m.PlaceID); err != nil {
			return err
		}
		if err := allowSupplyWrite(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SET LOCAL runsten.period_write = 'on'"); err != nil {
			return fmt.Errorf("enable period write: %w", err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO charging_measurements AS old
			(account_id,source,instance,external_key,charger,place_id,vehicle_id,started_at,ended_at,kwh,resolution_kwh,coverage,method,supply,periods)
			VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10,$11,$12,$13,$14,$15)
			ON CONFLICT (account_id,source,instance,external_key) DO UPDATE SET id=excluded.id,periods=excluded.periods,supply=excluded.supply,received_at=excluded.received_at,chosen_start=NULL,chosen_end=NULL,
			(charger,place_id,vehicle_id,started_at,ended_at,kwh,resolution_kwh,coverage,method)=
			(excluded.charger,excluded.place_id,excluded.vehicle_id,excluded.started_at,excluded.ended_at,excluded.kwh,
			excluded.resolution_kwh,excluded.coverage,excluded.method)
			WHERE old.periods IS DISTINCT FROM excluded.periods OR old.supply IS DISTINCT FROM excluded.supply OR (old.charger,old.place_id,old.vehicle_id,old.started_at,old.ended_at,old.kwh,old.resolution_kwh,old.coverage,old.method)
			IS DISTINCT FROM (excluded.charger,excluded.place_id,excluded.vehicle_id,excluded.started_at,excluded.ended_at,excluded.kwh,
				excluded.resolution_kwh,excluded.coverage,excluded.method)`,
			account, m.Source, m.Instance, m.ExternalKey, m.Charger, m.PlaceID, m.VehicleID, m.Start, m.End, m.KWh, m.ResolutionKWh, m.Coverage, m.Method, m.Supply, m.Periods)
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
		if err := lockMeasurement(ctx, tx, account, api.MeasurementWriter(ctx), k, ""); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM charging_measurements WHERE account_id=$1 AND source=$2 AND instance=$3 AND external_key=$4`, account, k.Source, k.Instance, k.ExternalKey)
		return err //nolint:wrapcheck // wrapped by inAccount
	})
}

// Keep a failed optional read from aborting the transaction that supplies
// the charge, including the response to an already committed place or cost edit.
// A nested pgx transaction is a savepoint in the same repeatable-read snapshot.
func enrichCharges(ctx context.Context, tx pgx.Tx, vehicle string, p api.PricedCharges) error {
	if len(p.Charges) == 0 {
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
		if c.Start.After.Before(c.End.Before) {
			starts = append(starts, c.Start.After)
			ends = append(ends, c.End.Before)
		}
	}
	if len(starts) == 0 {
		return nil
	}
	observations, err := readMeasurements(ctx, tx, `(vehicle_id IS NULL OR vehicle_id=$1)
		AND tstzrange(started_at,ended_at) && (SELECT range_agg(tstzrange(a,b)) FROM unnest($2::timestamptz[],$3::timestamptz[]) w(a,b))
		ORDER BY source,instance,external_key`, vehicle, starts, ends)
	if err != nil {
		return err
	}
	if len(observations) == 0 {
		return nil
	}
	candidates, vehicles, err := measurementCharges(ctx, tx, observations)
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

func measurementCharges(ctx context.Context, tx pgx.Tx, observations []core.ChargingMeasurement) ([]core.Charge, []string, error) {
	var starts, ends []time.Time
	for _, m := range observations {
		starts = append(starts, m.Start)
		ends = append(ends, m.End)
	}
	return scanVehicleCharges(ctx, tx, chargeEvents, `tstzrange(started_after,ended_before) &&
		(SELECT range_agg(tstzrange(a,b)) FROM unnest($1::timestamptz[],$2::timestamptz[]) w(a,b))`, starts, ends)
}

func readMeasurements(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]core.ChargingMeasurement, error) {
	rows, err := tx.Query(ctx, `SELECT source,instance,external_key,charger,coalesce(place_id::text,manual_place::text,''),coalesce(vehicle_id::text,''),
			started_at,ended_at,kwh,resolution_kwh,coverage,method,
			id::text,coalesce(chosen_vehicle::text,''),coalesce(chosen_place::text,''),chosen_start,chosen_end,supply,periods,
 coalesce((SELECT i.name FROM charger_installations i WHERE i.account_id=charging_measurements.account_id
 AND i.source=charging_measurements.source AND i.id::text=charging_measurements.instance AND i.place_id=charging_measurements.place_id),'')
		FROM charging_measurements WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("reading measurements: %w", err)
	}
	var observations []core.ChargingMeasurement
	var m core.ChargingMeasurement
	var start, end *time.Time
	_, err = pgx.ForEachRow(rows, []any{
		&m.Source, &m.Instance, &m.ExternalKey, &m.Charger, &m.PlaceID, &m.VehicleID,
		&m.Start, &m.End, &m.KWh, &m.ResolutionKWh, &m.Coverage, &m.Method,
		&m.ID, &m.ChosenVehicle, &m.ChosenPlace, &start, &end, &m.Supply, &m.Periods, &m.InstallationName,
	}, func() error {
		m.ChosenStart, m.ChosenEnd = time.Time{}, time.Time{}
		if start != nil && end != nil {
			m.ChosenStart, m.ChosenEnd = *start, *end
		}
		observations = append(observations, m)
		m.Periods = nil // Do not reuse the previous row’s JSON backing array.
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scanning measurements: %w", err)
	}
	return observations, nil
}

func lockMeasurementCharge(ctx context.Context, tx pgx.Tx, vehicle string, ref api.EventRef) error {
	query := `SELECT 1 FROM charges WHERE vehicle_id=$1 AND detected_at=$2 FOR SHARE`
	args := []any{vehicle, ref.DetectedAt}
	if ref.Source != "" {
		query = `SELECT 1 FROM imported_charges WHERE vehicle_id=$1 AND source=$2 AND source_id=$3 FOR SHARE`
		args = []any{vehicle, ref.Source, ref.SourceID}
	}
	tag, err := tx.Exec(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("locking charge for measurement: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return api.ErrNotFound
	}
	return nil
}

// EditMeasurement checks the charge again in the snapshot used for the edit.
// Neither a stale form nor a rebuilt detection ID can silently move a total.
func (s *Store) EditMeasurement(ctx context.Context, account, vehicle string, ref api.EventRef, edit api.MeasurementEdit) error {
	err := s.inAccountTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, account, func(tx pgx.Tx) error {
		// SaveDerivation replaces rows by deletion and insertion. Hold the
		// source row through commit. Under repeatable read a concurrent
		// replacement that wins the race raises a serialization failure.
		if err := lockMeasurementCharge(ctx, tx, vehicle, ref); err != nil {
			return err
		}
		where, args := eventRef(vehicle, ref)
		cs, err := scanChargesOf(ctx, tx, chargeEvents, where, args...)
		if err != nil {
			return err
		}
		if len(cs) != 1 {
			return api.ErrNotFound
		}
		places, err := queryPlaces(ctx, tx, "TRUE")
		if err != nil {
			return err
		}
		if err = matchMeasurements(ctx, tx, vehicle, cs, places); err != nil {
			return err
		}
		c := cs[0]
		p, _ := core.PlaceOf(c, places)
		start, end := c.Start.After, c.End.Before
		if !start.Before(end) || !edit.Start.Equal(start) || !edit.End.Equal(end) || edit.Place != p.ID {
			return api.ErrNotFound
		}
		// Source IDs can distinguish imported charges with identical windows,
		// but the persisted anchor cannot. Never acknowledge an ambiguous edit.
		if edit.Action == "save" || edit.Action == "choose" || edit.Action == "confirm" {
			peers, err := scanChargesOf(ctx, tx, chargeEvents, `vehicle_id=$1 AND started_after=$2 AND ended_before=$3`, vehicle, start, end)
			if err != nil {
				return err
			}
			matches := 0
			for _, peer := range peers {
				if place, _ := core.PlaceOf(peer, places); place.ID == p.ID {
					matches++
				}
			}
			if matches != 1 {
				return api.ErrNotFound
			}
		}
		var target *core.MeasurementOption
		for i, o := range c.Measurement.Options {
			if o.Reading.ID == edit.ID {
				target = &c.Measurement.Options[i]
			}
		}
		if edit.Action == "save" {
			if edit.KWh == nil || edit.Resolution == nil {
				return api.ErrNotFound
			}
			tag, err := tx.Exec(ctx, `INSERT INTO charging_measurements
				(account_id,source,instance,external_key,charger,vehicle_id,started_at,ended_at,kwh,resolution_kwh,coverage,method,manual_place)
				VALUES ($1,'@manual',$2::uuid::text,gen_random_uuid()::text,'manual',$2,$3,$4,$5,$6,'complete','manual',NULLIF($7,'')::uuid)
				ON CONFLICT (account_id,vehicle_id,started_at,ended_at) WHERE method='manual'
				DO UPDATE SET id=CASE WHEN (charging_measurements.kwh,charging_measurements.resolution_kwh)
                IS DISTINCT FROM (excluded.kwh,excluded.resolution_kwh) THEN excluded.id ELSE charging_measurements.id END,
                kwh=excluded.kwh,resolution_kwh=excluded.resolution_kwh
				WHERE charging_measurements.manual_place IS NOT DISTINCT FROM excluded.manual_place`, account, vehicle, start, end, *edit.KWh, *edit.Resolution, p.ID)
			if err == nil && tag.RowsAffected() == 0 {
				return api.ErrNotFound
			}
			return err //nolint:wrapcheck // wrapped by inAccountTx
		}
		if target == nil {
			return api.ErrNotFound
		}
		m := target.Reading
		switch edit.Action {
		case "remove":
			if m.Method != "manual" {
				return api.ErrNotFound
			}
			_, err = tx.Exec(ctx, `DELETE FROM charging_measurements WHERE id=$1 AND method='manual'`, m.ID)
		case "undo":
			if !target.Chosen && (!target.Confirm || m.ChosenVehicle != vehicle) {
				return api.ErrNotFound
			}
			_, err = tx.Exec(ctx, clearChoice+"id=$1", m.ID)
		case "choose", "confirm":
			if !target.Selectable || target.Confirm != (edit.Action == "confirm") {
				return api.ErrNotFound
			}
			// A correction may have moved the previous selection out of the
			// candidate list. Release its slot even when it is no longer visible.
			if _, err = tx.Exec(ctx, clearChoice+`chosen_vehicle=$1 AND chosen_start=$2 AND chosen_end=$3`, vehicle, start, end); err != nil {
				return fmt.Errorf("clearing choice: %w", err)
			}
			_, err = tx.Exec(ctx, `UPDATE charging_measurements SET chosen_vehicle=$2,chosen_start=$3,chosen_end=$4,chosen_place=NULLIF($5,'')::uuid,
				started_at=CASE WHEN method='manual' THEN $3 ELSE started_at END,
				ended_at=CASE WHEN method='manual' THEN $4 ELSE ended_at END,
				manual_place=CASE WHEN method='manual' THEN NULLIF($5,'')::uuid ELSE NULL END WHERE id=$1`, m.ID, vehicle, start, end, p.ID)
		default:
			return api.ErrNotFound
		}
		return err //nolint:wrapcheck // wrapped by inAccountTx
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "40001") {
		return api.ErrNotFound
	}
	return err
}

const clearChoice = `UPDATE charging_measurements SET chosen_vehicle=NULL,chosen_start=NULL,chosen_end=NULL,chosen_place=NULL WHERE `

// UnassignedMeasurements includes observations that have no charge at all.
// Expand from the batch to the affected vehicles, then resolve their charges
// with all competitors, including sessions outside this batch.
func (s *Store) UnassignedMeasurements(ctx context.Context, account string, from time.Time, cursor string) ([]api.UnassignedMeasurement, string, error) {
	var out []api.UnassignedMeasurement
	var next string
	err := s.readInAccount(ctx, account, func(tx pgx.Tx) error {
		const batch = 100
		ms, err := readMeasurements(ctx, tx, `ended_at>$1 AND ($2='' OR id>NULLIF($2,'')::uuid) ORDER BY id LIMIT $3`, from, cursor, batch+1)
		if err != nil || len(ms) == 0 {
			return err
		}
		if len(ms) > batch {
			ms = ms[:batch]
			next = ms[batch-1].ID
		}
		cs, vs, err := measurementCharges(ctx, tx, ms)
		if err != nil {
			return err
		}
		places, err := queryPlaces(ctx, tx, "TRUE")
		if err != nil {
			return err
		}
		byVehicle := map[string][]core.Charge{}
		for i, c := range cs {
			byVehicle[vs[i]] = append(byVehicle[vs[i]], c)
		}
		limits := api.AccountLimits{HistoryFrom: from}
		targets := map[string][]api.MeasurementTarget{}
		used := map[string]map[time.Time]bool{}
		for v, page := range byVehicle {
			if err := matchMeasurements(ctx, tx, v, page, places); err != nil {
				return err
			}
			// All peers with the same window overlap the same batch, including
			// hidden imports. Count per vehicle as the persisted choice does.
			type anchor struct {
				place      string
				start, end time.Time
			}
			anchors := make([]anchor, len(page))
			count := make(map[anchor]int, len(page))
			for i, c := range page {
				place, _ := core.PlaceOf(c, places)
				anchors[i] = anchor{place.ID, c.Start.After.UTC(), c.End.Before.UTC()}
				count[anchors[i]]++
			}
			for i, c := range page {
				if !limits.HidesCharge(c) && count[anchors[i]] == 1 {
					for _, o := range c.Measurement.Options {
						if o.Selectable {
							id := o.Reading.ID
							targets[id] = append(targets[id], api.MeasurementTarget{Vehicle: v, Charge: api.ChargeEventID(c.DetectedAt, c.Import)})
						}
					}
				}
				if m := c.Measurement.Selected; m != nil {
					if used[m.ID] == nil {
						used[m.ID] = map[time.Time]bool{}
					}
					for _, p := range m.Periods {
						used[m.ID][p.Start] = true
					}
				}
			}
		}
		for _, m := range ms {
			if used[m.ID] != nil && len(m.Periods) == 0 {
				continue
			}
			if rest := m.Unassigned(used[m.ID]); rest != nil && rest.End.After(from) {
				out = append(out, api.UnassignedMeasurement{Reading: *rest, Targets: targets[m.ID]})
			}
		}
		return nil
	})
	return out, next, err
}

// MeasurementSources keeps latest session coverage independent of late corrections.
func (s *Store) MeasurementSources(ctx context.Context, account string, from time.Time) ([]api.MeasurementSource, error) {
	var out []api.MeasurementSource
	err := s.readInAccount(ctx, account, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT ON (p.id,m.charger,m.source,m.instance)
 p.name,p.id::text,dense_rank() OVER (PARTITION BY p.id ORDER BY m.charger),
 CASE lower(m.charger) WHEN 'zappi' THEN 'Zappi' WHEN 'wallbox' THEN 'Wallbox' ELSE 'other' END,
 CASE WHEN lower(m.source) IN ('ha','homeassistant','home-assistant','home_assistant') THEN 'Home Assistant'
 WHEN lower(m.source)='evcc' THEN 'evcc' ELSE 'other' END,
 coalesce(m.vehicle_id::text,''),greatest(min(m.started_at) OVER path,$1),m.ended_at,max(m.received_at) OVER path,m.coverage
 FROM charging_measurements m JOIN places p ON (p.account_id,p.id)=(m.account_id,m.place_id)
 WHERE m.ended_at>$1 AND m.method<>'manual'
 WINDOW path AS (PARTITION BY p.id,m.charger,m.source,m.instance)
 ORDER BY p.id,m.charger,m.source,m.instance,m.ended_at DESC,m.received_at DESC NULLS LAST,m.id`, from)
		if err != nil {
			return fmt.Errorf("querying sources: %w", err)
		}
		var x api.MeasurementSource
		_, err = pgx.ForEachRow(rows, []any{&x.Place, &x.PlaceID, &x.Number, &x.Charger, &x.Via, &x.Vehicle, &x.FirstObservedAt, &x.End, &x.Received, &x.Coverage}, func() error { out = append(out, x); return nil })
		if err != nil {
			return fmt.Errorf("scanning sources: %w", err)
		}
		return nil
	})
	return out, err
}

// PutChargerPower keeps the newest sample even if delivery is out of order.
func (s *Store) PutChargerPower(ctx context.Context, account, vehicle string, detected time.Time, p api.PowerReport) error {
	return s.inAccount(ctx, account, func(tx pgx.Tx) error {
		writer := api.MeasurementWriter(ctx)
		return savePower(ctx, tx, account, vehicle, detected, p, writer)
	})
}

func savePower(ctx context.Context, tx pgx.Tx, account, vehicle string, detected time.Time, p api.PowerReport, writer string) error {
	if writer == "" || p.Place == "" {
		return api.ErrNotFound
	}
	var matches bool
	err := tx.QueryRow(ctx, `SELECT place_id=$5 FROM charger_installations WHERE account_id=$1 AND writer=$2 AND source=$3 AND id=$4 FOR SHARE`, account, writer, p.Source, p.Instance, p.Place).Scan(&matches)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("checking charger binding: %w", err)
	}
	if !matches {
		return api.ErrChargeElsewhere
	}
	_, err = tx.Exec(ctx, `INSERT INTO charger_power AS old(account_id,vehicle_id,detected_at,sampled_at,power_w,installation_id,supply)
 VALUES ($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (account_id,vehicle_id) DO UPDATE SET installation_id=excluded.installation_id,detected_at=excluded.detected_at,
 sampled_at=excluded.sampled_at,power_w=excluded.power_w,supply=excluded.supply
 WHERE (excluded.detected_at>old.detected_at OR (excluded.detected_at=old.detected_at AND (old.installation_id=excluded.installation_id OR excluded.sampled_at>=old.sampled_at+interval '90 seconds')))
 AND excluded.sampled_at>old.sampled_at`, account, vehicle, detected, p.At, p.Watts, p.Instance, p.Supply)
	if err != nil {
		return fmt.Errorf("saving charger power: %w", err)
	}
	return nil
}

// ChargerPower never carries a sample over to a subsequent charge.
func (s *Store) ChargerPower(ctx context.Context, account, vehicle, place string, detected time.Time) (*api.ChargerPower, error) {
	var out *api.ChargerPower
	err := s.readInAccount(ctx, account, func(tx pgx.Tx) error {
		var p api.ChargerPower
		err := tx.QueryRow(ctx, `SELECT p.sampled_at,p.power_w,p.supply FROM charger_power p JOIN charger_installations i
 ON i.account_id=p.account_id AND i.id=p.installation_id
 WHERE p.vehicle_id=$1 AND p.detected_at=$2 AND i.writer IS NOT NULL AND i.place_id=$3`, vehicle, detected, place).Scan(&p.At, &p.Watts, &p.Supply)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading charger power: %w", err)
		}
		p.At = p.At.UTC()
		out = &p
		return nil
	})
	return out, err
}
