package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Settled is what a vehicle has to hand on to its account's webhooks (ADR 0056 §5): the
// trips and charges its derivation settled since its publish cursor.
type Settled struct {
	// First: the vehicle has no publish cursor yet. Its first is put at To, and nothing
	// of the past is handed on.
	First bool
	// From is the publish cursor, To the derivation's settled_at: the events detected
	// in (From, To] are settled and not handed on yet.
	From, To time.Time
	// Trips and Charges are their detection times, oldest first: derived ones only,
	// observed or reconstructed, never imported. Empty when First.
	Trips, Charges []time.Time
	// Wanted are the events the account's enabled webhooks want, by type.
	Wanted map[string]bool
	// Broker: the account has an MQTT broker, which gets every event (ADR 0056 §8).
	Broker bool
}

// Due reports whether the cursor moves: a first one to put, or events settled since it.
func (s Settled) Due() bool { return !s.To.IsZero() && (s.First || s.To.After(s.From)) }

// Released is an event queued for every enabled webhook of the account that wants its
// type, with its payload, built once and frozen.
type Released struct {
	Type    string
	Payload []byte
}

// SettledEvents returns what the vehicle has to hand on. A vehicle never derived has
// nothing (To is zero).
func (s *Store) SettledEvents(ctx context.Context, accountID, vehicleID string) (Settled, error) {
	var out Settled
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT settled_at FROM derivation_cursors WHERE vehicle_id = $1", vehicleID).Scan(&out.To)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("derivation cursor: %w", err)
		}
		out.To = out.To.UTC()
		err = tx.QueryRow(ctx, "SELECT published_until FROM publish_cursors WHERE vehicle_id = $1", vehicleID).Scan(&out.From)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out.First = true
			return nil
		case err != nil:
			return fmt.Errorf("publish cursor: %w", err)
		}
		out.From = out.From.UTC()
		if !out.To.After(out.From) {
			return nil
		}
		for _, e := range []struct {
			table string
			into  *[]time.Time
		}{{"trips", &out.Trips}, {"charges", &out.Charges}} {
			if *e.into, err = detectedIn(ctx, tx, e.table, vehicleID, out.From, out.To); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, "SELECT DISTINCT unnest(events) FROM webhook_endpoints WHERE disabled_at IS NULL")
		if err != nil {
			return fmt.Errorf("webhooks' events: %w", err)
		}
		events, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("webhooks' events: %w", err)
		}
		out.Wanted = make(map[string]bool, len(events))
		for _, e := range events {
			out.Wanted[e] = true
		}
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM mqtt_brokers)").Scan(&out.Broker); err != nil {
			return fmt.Errorf("account's broker: %w", err)
		}
		return nil
	})
	return out, err
}

// detectedIn returns the detection times of the table's events detected in (from, to].
func detectedIn(ctx context.Context, tx pgx.Tx, table, vehicleID string, from, to time.Time) ([]time.Time, error) {
	rows, err := tx.Query(ctx, "SELECT detected_at FROM "+table+
		" WHERE vehicle_id = $1 AND detected_at > $2 AND detected_at <= $3 ORDER BY detected_at", vehicleID, from, to)
	if err != nil {
		return nil, fmt.Errorf("settled %s: %w", table, err)
	}
	ats, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("settled %s: %w", table, err)
	}
	for i := range ats {
		ats[i] = ats[i].UTC()
	}
	return ats, nil
}

// ReleaseEvents queues events, due at at, for the account's enabled webhooks that want
// each one's type, and moves the vehicle's publish cursor from settled.From to
// settled.To, in one transaction: nothing is lost nor queued twice. A cursor that moved
// since settled was read is left alone, and nothing is queued. moved tells whether this
// call moved the cursor from settled.From: the events are this caller's to hand on, to
// the broker as well, and another collector's otherwise.
func (s *Store) ReleaseEvents(ctx context.Context, accountID, vehicleID string, settled Settled, events []Released, at time.Time) (moved bool, err error) {
	if !settled.Due() {
		return false, nil
	}
	if settled.First && len(events) > 0 {
		return false, errors.New("publish cursor: events released on a first cursor")
	}
	at = at.Truncate(time.Microsecond)
	err = s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if settled.First {
			// A cursor put meanwhile stays.
			if _, err := tx.Exec(ctx, `INSERT INTO publish_cursors (account_id, vehicle_id, published_until) VALUES ($1, $2, $3)
				ON CONFLICT (vehicle_id) DO NOTHING`, accountID, vehicleID, settled.To); err != nil {
				return fmt.Errorf("publish cursor: %w", err)
			}
			return nil
		}
		tag, err := tx.Exec(ctx, "UPDATE publish_cursors SET published_until = $3 WHERE vehicle_id = $1 AND published_until = $2",
			vehicleID, settled.From, settled.To)
		if err != nil {
			return fmt.Errorf("publish cursor: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		moved = true
		for _, e := range events {
			_, err := tx.Exec(ctx, `
				INSERT INTO webhook_deliveries (account_id, endpoint_id, vehicle_id, event_type, payload, created_at, next_attempt_at)
				SELECT account_id, id, $1, $2, $3, $4, $4 FROM webhook_endpoints
				WHERE disabled_at IS NULL AND $2 = ANY (events)`, vehicleID, e.Type, e.Payload, at)
			if err != nil {
				return fmt.Errorf("queue %s: %w", e.Type, err)
			}
		}
		return nil
	})
	return moved && err == nil, err
}
