package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
)

// The account's webhooks (webhook_endpoints) and their deliveries (webhook_deliveries).
// A secret is sealed as the MQTT broker's password, bound to the account and to its
// column: copied into another account's row, or into another column, it does not open.

// webhookSecretData is what a webhook's secret is sealed with, beside the account: the
// column it is stored in, secret or previous_secret. A rotation opens the current one and
// seals it again for previous_secret: neither column's value opens as the other's.
func webhookSecretData(accountID, column string) []byte {
	return []byte(accountID + "/webhook_endpoints." + column)
}

const webhookColumns = `id, url, description, events, previous_secret_until, disabled_at, coalesce(disabled_reason, ''),
	created_at, updated_at`

func scanWebhook(row pgx.Row) (api.Webhook, error) {
	var w api.Webhook
	var previousUntil, disabledAt *time.Time
	if err := row.Scan(&w.ID, &w.URL, &w.Description, &w.Events, &previousUntil, &disabledAt, &w.DisabledReason,
		&w.CreatedAt, &w.UpdatedAt); err != nil {
		return api.Webhook{}, err //nolint:wrapcheck // wrapped by the callers
	}
	w.PreviousSecretUntil, w.DisabledAt = utcOrZero(previousUntil), utcOrZero(disabledAt)
	w.CreatedAt, w.UpdatedAt = w.CreatedAt.UTC(), w.UpdatedAt.UTC()
	return w, nil
}

// Webhooks implements api.Webhooks.
func (s *Store) Webhooks(ctx context.Context, accountID string) ([]api.Webhook, error) {
	var out []api.Webhook
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+webhookColumns+" FROM webhook_endpoints ORDER BY created_at, id")
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Webhook, error) { return scanWebhook(r) })
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	return out, err
}

// Webhook implements api.Webhooks.
func (s *Store) Webhook(ctx context.Context, accountID, id string) (api.Webhook, error) {
	var w api.Webhook
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		w, err = scanWebhook(tx.QueryRow(ctx, "SELECT "+webhookColumns+" FROM webhook_endpoints WHERE id = $1", id))
		if errors.Is(err, pgx.ErrNoRows) {
			return api.ErrNotFound
		}
		return err
	})
	return w, err
}

// CreateWebhook implements api.Webhooks.
func (s *Store) CreateWebhook(ctx context.Context, accountID string, w api.Webhook, secret string, at time.Time) (api.Webhook, error) {
	sealed := s.box.Seal([]byte(secret), webhookSecretData(accountID, "secret"))
	var out api.Webhook
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		// Counted under the lock: two creations at once cannot both pass at MaxWebhooks - 1.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('runsten_webhooks:' || $1))", accountID); err != nil {
			return fmt.Errorf("webhooks lock: %w", err)
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM webhook_endpoints").Scan(&n); err != nil {
			return fmt.Errorf("count webhooks: %w", err)
		}
		if n >= api.MaxWebhooks {
			return api.ErrTooManyWebhooks
		}
		var err error
		out, err = scanWebhook(tx.QueryRow(ctx, `
			INSERT INTO webhook_endpoints (account_id, url, description, events, secret, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $6) RETURNING `+webhookColumns,
			accountID, w.URL, w.Description, w.Events, sealed, at.Truncate(time.Microsecond)))
		return err
	})
	return out, err
}

// UpdateWebhook implements api.Webhooks. An address enabled, or given another URL, starts
// its failures afresh.
func (s *Store) UpdateWebhook(ctx context.Context, accountID, id string, c api.WebhookChange, at time.Time) error {
	var enable, disable bool
	if c.Enabled != nil {
		enable, disable = *c.Enabled, !*c.Enabled
	}
	var events []string
	if c.Events != nil {
		events = c.Events
	}
	return s.updateWebhook(ctx, accountID, `
		UPDATE webhook_endpoints SET
			url = coalesce($2, url), description = coalesce($3, description), events = coalesce($4, events),
			disabled_at = CASE WHEN $5 THEN NULL WHEN $6 THEN coalesce(disabled_at, $7) ELSE disabled_at END,
			disabled_reason = CASE WHEN $5 THEN NULL WHEN $6 THEN coalesce(disabled_reason, 'user') ELSE disabled_reason END,
			failing_since = CASE WHEN $5 OR $2 <> url THEN NULL ELSE failing_since END,
			updated_at = $7
		WHERE id = $1`,
		id, c.URL, c.Description, events, enable, disable, at.Truncate(time.Microsecond))
}

// RotateWebhookSecret implements api.Webhooks: the current secret, opened under the row's
// lock, is sealed again for previous_secret.
func (s *Store) RotateWebhookSecret(ctx context.Context, accountID, id, secret string, at, previousUntil time.Time) (api.Webhook, error) {
	var out api.Webhook
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var current []byte
		err := tx.QueryRow(ctx, "SELECT secret FROM webhook_endpoints WHERE id = $1 FOR UPDATE", id).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return api.ErrNotFound
		}
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		previous, err := s.box.Open(current, webhookSecretData(accountID, "secret"))
		if err != nil {
			return fmt.Errorf("webhook secret for account %s: %w", accountID, err)
		}
		out, err = scanWebhook(tx.QueryRow(ctx, `
			UPDATE webhook_endpoints SET previous_secret = $2, previous_secret_until = $3, secret = $4, updated_at = $5
			WHERE id = $1 RETURNING `+webhookColumns,
			id, s.box.Seal(previous, webhookSecretData(accountID, "previous_secret")), previousUntil.Truncate(time.Microsecond),
			s.box.Seal([]byte(secret), webhookSecretData(accountID, "secret")), at.Truncate(time.Microsecond)))
		return err
	})
	return out, err
}

// DeleteWebhook implements api.Webhooks: its deliveries go with it.
func (s *Store) DeleteWebhook(ctx context.Context, accountID, id string) error {
	return s.updateWebhook(ctx, accountID, "DELETE FROM webhook_endpoints WHERE id = $1", id)
}

// updateWebhook runs a statement on the account's webhook $1: api.ErrNotFound when it
// touches none.
func (s *Store) updateWebhook(ctx context.Context, accountID, sql string, args ...any) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, args...)
		switch {
		case err != nil:
			return err //nolint:wrapcheck // wrapped by inAccount
		case tag.RowsAffected() == 0:
			return api.ErrNotFound
		}
		return nil
	})
}

const deliveryColumns = `id, event_type, created_at, attempts, next_attempt_at, last_attempt_at, coalesce(last_status, 0),
	coalesce(last_failure, ''), delivered_at, abandoned_at`

func scanDelivery(row pgx.Row) (api.WebhookDelivery, error) {
	var d api.WebhookDelivery
	var next, last, delivered, abandoned *time.Time
	if err := row.Scan(&d.ID, &d.EventType, &d.CreatedAt, &d.Attempts, &next, &last, &d.LastStatus, &d.LastFailure,
		&delivered, &abandoned); err != nil {
		return api.WebhookDelivery{}, err //nolint:wrapcheck // wrapped by the callers
	}
	d.CreatedAt = d.CreatedAt.UTC()
	d.NextAttemptAt, d.LastAttemptAt = utcOrZero(next), utcOrZero(last)
	d.DeliveredAt, d.AbandonedAt = utcOrZero(delivered), utcOrZero(abandoned)
	return d, nil
}

// QueueWebhookTest implements api.Webhooks.
func (s *Store) QueueWebhookTest(ctx context.Context, accountID, id string, payload []byte, at time.Time) (api.WebhookDelivery, error) {
	var d api.WebhookDelivery
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		d, err = scanDelivery(tx.QueryRow(ctx, `
			INSERT INTO webhook_deliveries (account_id, endpoint_id, event_type, payload, created_at, next_attempt_at)
			SELECT account_id, id, $2, $3, $4, $4 FROM webhook_endpoints WHERE id = $1
			RETURNING `+deliveryColumns,
			id, api.EventWebhookTest, payload, at.Truncate(time.Microsecond)))
		if errors.Is(err, pgx.ErrNoRows) {
			return api.ErrNotFound
		}
		return err
	})
	return d, err
}

// WebhookDeliveries implements api.Webhooks.
func (s *Store) WebhookDeliveries(ctx context.Context, accountID, id string, limit int) ([]api.WebhookDelivery, error) {
	var out []api.WebhookDelivery
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var found bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM webhook_endpoints WHERE id = $1)", id).Scan(&found); err != nil {
			return err //nolint:wrapcheck // wrapped by readInAccount
		}
		if !found {
			return api.ErrNotFound
		}
		rows, err := tx.Query(ctx, "SELECT "+deliveryColumns+` FROM webhook_deliveries WHERE endpoint_id = $1
			ORDER BY created_at DESC, id DESC LIMIT $2`, id, limit)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by readInAccount
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.WebhookDelivery, error) { return scanDelivery(r) })
		return err //nolint:wrapcheck // wrapped by readInAccount
	})
	return out, err
}

// webhookSecret opens a webhook's sealed secret, of the column it was read from.
func (s *Store) webhookSecret(accountID, column string, sealed []byte) (string, error) {
	plain, err := s.box.Open(sealed, webhookSecretData(accountID, column))
	if err != nil {
		return "", fmt.Errorf("webhook secret for account %s: %w", accountID, err)
	}
	return string(plain), nil
}
