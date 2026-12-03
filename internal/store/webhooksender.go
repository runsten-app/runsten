package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/webhook/sender"
)

// The queue of the webhooks' deliveries, as the collector's sender takes it
// (webhook/sender.Store): the addresses due across the accounts, identifiers only
// (runsten_webhooks_due); each delivery claimed, its secrets opened, and its attempt
// recorded within its account.

// DueWebhooks implements sender.Store.
func (s *Store) DueWebhooks(ctx context.Context, at time.Time, skipAccounts, skipEndpoints []string, limit int) ([]sender.Due, error) {
	if skipAccounts == nil {
		skipAccounts = []string{}
	}
	if skipEndpoints == nil {
		skipEndpoints = []string{}
	}
	rows, err := s.pool.Query(ctx, "SELECT account_id, endpoint_id FROM runsten_webhooks_due($1, $2, $3, $4)",
		at, skipAccounts, skipEndpoints, limit)
	if err != nil {
		return nil, fmt.Errorf("webhooks due: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sender.Due, error) {
		var d sender.Due
		err := r.Scan(&d.AccountID, &d.EndpointID)
		return d, err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return nil, fmt.Errorf("webhooks due: %w", err)
	}
	return out, nil
}

// ClaimWebhookDelivery implements sender.Store: the delivery due the longest, a row
// locked by another claim passed over, is held until leaseUntil; its address's secrets
// are opened, the previous one while it still signs.
func (s *Store) ClaimWebhookDelivery(ctx context.Context, accountID, endpointID string, at, leaseUntil time.Time) (sender.Delivery, bool, error) {
	d := sender.Delivery{AccountID: accountID, EndpointID: endpointID}
	var current, previous []byte
	var previousUntil *time.Time
	found := false
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE webhook_deliveries d SET next_attempt_at = $3
			FROM webhook_endpoints e
			WHERE d.id = (SELECT id FROM webhook_deliveries WHERE endpoint_id = $1 AND next_attempt_at <= $2
					ORDER BY next_attempt_at, id LIMIT 1 FOR UPDATE SKIP LOCKED)
				AND e.id = d.endpoint_id AND e.disabled_at IS NULL
			RETURNING d.id, d.payload, d.attempts, e.url, e.secret, e.previous_secret, e.previous_secret_until`,
			endpointID, at, leaseUntil.Truncate(time.Microsecond)).Scan(
			&d.ID, &d.Payload, &d.Attempts, &d.URL, &current, &previous, &previousUntil)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	if err != nil || !found {
		return sender.Delivery{}, false, err
	}
	secret, err := s.webhookSecret(accountID, "secret", current)
	if err != nil {
		return sender.Delivery{}, false, err
	}
	d.Secrets = []string{secret}
	if previous != nil && previousUntil != nil && previousUntil.After(at) {
		p, err := s.webhookSecret(accountID, "previous_secret", previous)
		if err != nil {
			return sender.Delivery{}, false, err
		}
		d.Secrets = append(d.Secrets, p)
	}
	return d, true, nil
}

// RecordWebhookAttempt implements sender.Store, in one transaction: the delivery's
// attempt, then its address's failures, and the address disabled with its deliveries
// pending abandoned when it is gone or has failed since r.FailingSince. An address
// whose URL changed since the claim is left as it is: the attempt was not to it.
func (s *Store) RecordWebhookAttempt(ctx context.Context, d sender.Delivery, r sender.Result) (string, error) {
	at := r.At.Truncate(time.Microsecond)
	var status *int
	if r.Status != 0 {
		status = &r.Status
	}
	var failure *string
	var delivered, abandoned, next *time.Time
	switch {
	case r.Delivered():
		delivered = &at
	case r.Next.IsZero():
		failure, abandoned = &r.Fail, &at
	default:
		n := r.Next.Truncate(time.Microsecond)
		failure, next = &r.Fail, &n
	}
	var reason string
	err := s.inAccount(ctx, d.AccountID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE webhook_deliveries SET attempts = attempts + 1, last_attempt_at = $2, last_status = $3,
				last_failure = $4, delivered_at = $5, abandoned_at = $6, next_attempt_at = $7
			WHERE id = $1 AND delivered_at IS NULL AND abandoned_at IS NULL`,
			d.ID, at, status, failure, delivered, abandoned, next); err != nil {
			return fmt.Errorf("delivery: %w", err)
		}
		if r.Delivered() {
			_, err := tx.Exec(ctx, "UPDATE webhook_endpoints SET failing_since = NULL WHERE id = $1 AND url = $2",
				d.EndpointID, d.URL)
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		err := tx.QueryRow(ctx, `
			UPDATE webhook_endpoints SET failing_since = coalesce(failing_since, $2),
				disabled_reason = CASE WHEN disabled_at IS NOT NULL THEN disabled_reason
					WHEN $3 THEN $5 WHEN coalesce(failing_since, $2) <= $4 THEN $6 END,
				disabled_at = CASE WHEN disabled_at IS NOT NULL THEN disabled_at
					WHEN $3 OR coalesce(failing_since, $2) <= $4 THEN $2 END
			WHERE id = $1 AND url = $7
			RETURNING CASE WHEN disabled_at = $2 THEN disabled_reason ELSE '' END`,
			d.EndpointID, at, r.Gone, r.FailingSince, api.DisabledGone, api.DisabledFailing, d.URL).Scan(&reason)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted meanwhile, with its deliveries, or its URL changed
		}
		if err != nil {
			return fmt.Errorf("address: %w", err)
		}
		if reason == "" {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE webhook_deliveries SET abandoned_at = $2, next_attempt_at = NULL
			WHERE endpoint_id = $1 AND next_attempt_at IS NOT NULL`, d.EndpointID, at)
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	return reason, err
}

// AbandonWebhookDeliveries implements sender.Store.
func (s *Store) AbandonWebhookDeliveries(ctx context.Context, queuedBefore, at time.Time) (int, error) {
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT runsten_abandon_webhook_deliveries($1, $2)", queuedBefore, at.Truncate(time.Microsecond)).
		Scan(&n); err != nil {
		return 0, fmt.Errorf("abandoning the webhooks' deliveries: %w", err)
	}
	return n, nil
}

// PurgeWebhookDeliveries implements sender.Store.
func (s *Store) PurgeWebhookDeliveries(ctx context.Context, before time.Time) (int, error) {
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT runsten_purge_webhook_deliveries($1)", before).Scan(&n); err != nil {
		return 0, fmt.Errorf("purging the webhooks' deliveries: %w", err)
	}
	return n, nil
}
