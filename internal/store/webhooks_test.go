package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
)

// TestWebhookLifecycle: a webhook is stored with its secret sealed, read back without
// it, changed, disabled and enabled, its secret rotated; a test is queued and listed;
// another account sees none of it; the webhook's deletion takes its deliveries.
func TestWebhookLifecycle(t *testing.T) {
	s, dbURL := testStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 30, 8, 0, 0, 123456789, time.UTC)
	us := t0.Truncate(time.Microsecond)
	a, err := s.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ws, err := s.Webhooks(ctx, a); err != nil || len(ws) != 0 {
		t.Fatalf("none: %v, %v", ws, err)
	}

	in := api.Webhook{URL: "https://n8n.example.com/webhook/x?token=1", Description: "n8n", Events: []string{api.EventChargeCompleted}}
	created, err := s.CreateWebhook(ctx, a, in, "whsec_first", t0)
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	w, err := s.Webhook(ctx, a, id)
	if err != nil || w.ID != id || !reflect.DeepEqual(w, created) || w.URL != in.URL || w.Description != "n8n" || !slices.Equal(w.Events, in.Events) ||
		!w.DisabledAt.IsZero() || w.DisabledReason != "" || !w.PreviousSecretUntil.IsZero() ||
		!w.CreatedAt.Equal(us) || !w.UpdatedAt.Equal(us) {
		t.Fatalf("webhook = %+v, %v", w, err)
	}

	db, err := pgx.Connect(ctx, dbURL) // the owner, outside RLS
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close(ctx) }()
	secrets := func() (current, previous []byte) {
		t.Helper()
		if err := db.QueryRow(ctx, "SELECT secret, previous_secret FROM webhook_endpoints WHERE id = $1", id).Scan(&current, &previous); err != nil {
			t.Fatal(err)
		}
		return current, previous
	}
	first, _ := secrets()
	if got, err := s.webhookSecret(a, "secret", first); err != nil || got != "whsec_first" || string(first) == "whsec_first" {
		t.Errorf("sealed secret opens to %q, %v", got, err)
	}
	if _, err := s.webhookSecret(other, "secret", first); err == nil {
		t.Error("the secret opens for another account")
	}

	// Another account sees nothing, changes nothing.
	if ws, err := s.Webhooks(ctx, other); err != nil || len(ws) != 0 {
		t.Errorf("another account's list: %v, %v", ws, err)
	}
	if _, err := s.Webhook(ctx, other, id); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another account's read: %v", err)
	}
	enabled, disabled := true, false
	for name, err := range map[string]error{
		"update": s.UpdateWebhook(ctx, other, id, api.WebhookChange{Enabled: &disabled}, t0),
		"delete": s.DeleteWebhook(ctx, other, id),
	} {
		if !errors.Is(err, api.ErrNotFound) {
			t.Errorf("another account's %s: %v", name, err)
		}
	}
	if _, err := s.RotateWebhookSecret(ctx, other, id, "whsec_x", t0, t0); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another account's rotation: %v", err)
	}
	if _, err := s.QueueWebhookTest(ctx, other, id, []byte(`{}`), t0); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another account's test: %v", err)
	}
	if _, err := s.WebhookDeliveries(ctx, other, id, 10); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another account's deliveries: %v", err)
	}

	// Changed: only what is set.
	url := "https://hooks.example.org/runsten"
	t1 := t0.Add(time.Hour)
	if err := s.UpdateWebhook(ctx, a, id, api.WebhookChange{URL: &url}, t1); err != nil {
		t.Fatal(err)
	}
	if w, _ = s.Webhook(ctx, a, id); w.URL != url || w.Description != "n8n" || !slices.Equal(w.Events, in.Events) ||
		!w.UpdatedAt.Equal(t1.Truncate(time.Microsecond)) {
		t.Errorf("after the URL changed: %+v", w)
	}
	both := []string{api.EventChargeCompleted, api.EventTripCompleted}
	empty := ""
	if err := s.UpdateWebhook(ctx, a, id, api.WebhookChange{Description: &empty, Events: both}, t1); err != nil {
		t.Fatal(err)
	}
	if w, _ = s.Webhook(ctx, a, id); w.URL != url || w.Description != "" || !slices.Equal(w.Events, both) {
		t.Errorf("after the events changed: %+v", w)
	}

	// Disabled by the collector, then by the user: the first reason stays; enabled again.
	if _, err := db.Exec(ctx, "UPDATE webhook_endpoints SET disabled_at = $2, disabled_reason = 'failing' WHERE id = $1", id, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateWebhook(ctx, a, id, api.WebhookChange{Enabled: &disabled}, t1); err != nil {
		t.Fatal(err)
	}
	if w, _ = s.Webhook(ctx, a, id); w.DisabledReason != api.DisabledFailing || !w.DisabledAt.Equal(us) {
		t.Errorf("disabled again: %+v", w)
	}
	if err := s.UpdateWebhook(ctx, a, id, api.WebhookChange{Enabled: &enabled}, t1); err != nil {
		t.Fatal(err)
	}
	if w, _ = s.Webhook(ctx, a, id); !w.DisabledAt.IsZero() || w.DisabledReason != "" {
		t.Errorf("enabled: %+v", w)
	}
	if err := s.UpdateWebhook(ctx, a, id, api.WebhookChange{Enabled: &disabled}, t1); err != nil {
		t.Fatal(err)
	}
	if w, _ = s.Webhook(ctx, a, id); w.DisabledReason != api.DisabledByUser || !w.DisabledAt.Equal(t1.Truncate(time.Microsecond)) {
		t.Errorf("disabled by the user: %+v", w)
	}

	// Rotated: the first secret moves to previous_secret, sealed for that column only.
	until := t1.Add(api.SecretOverlap)
	rotated, err := s.RotateWebhookSecret(ctx, a, id, "whsec_second", t1, until)
	if err != nil {
		t.Fatal(err)
	}
	if !rotated.PreviousSecretUntil.Equal(until.Truncate(time.Microsecond)) || !rotated.UpdatedAt.Equal(t1.Truncate(time.Microsecond)) {
		t.Errorf("rotated: %+v", rotated)
	}
	if w, _ = s.Webhook(ctx, a, id); !reflect.DeepEqual(w, rotated) {
		t.Errorf("read after the rotation: %+v, returned %+v", w, rotated)
	}
	current, previous := secrets()
	if got, err := s.webhookSecret(a, "secret", current); err != nil || got != "whsec_second" {
		t.Errorf("current secret: %q, %v", got, err)
	}
	if got, err := s.webhookSecret(a, "previous_secret", previous); err != nil || got != "whsec_first" {
		t.Errorf("previous secret: %q, %v", got, err)
	}
	if _, err := s.webhookSecret(a, "secret", previous); err == nil {
		t.Error("the previous secret opens as the current one")
	}
	if _, err := s.webhookSecret(a, "previous_secret", current); err == nil {
		t.Error("the current secret opens as the previous one")
	}

	// A test, due at once, listed newest first.
	var queued []string
	for i := range 3 {
		d, err := s.QueueWebhookTest(ctx, a, id, []byte(`{"type":"webhook.test"}`), t1.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if d.ID == "" || d.EventType != api.EventWebhookTest || d.Attempts != 0 || !d.NextAttemptAt.Equal(d.CreatedAt) ||
			!d.LastAttemptAt.IsZero() || d.LastStatus != 0 || d.LastFailure != "" {
			t.Errorf("queued: %+v", d)
		}
		queued = append(queued, d.ID)
	}
	ds, err := s.WebhookDeliveries(ctx, a, id, 2)
	if err != nil || len(ds) != 2 || ds[0].ID != queued[2] || ds[1].ID != queued[1] {
		t.Errorf("deliveries = %+v, %v", ds, err)
	}
	// A delivery is the account's alone: another account does not see it, even by its ID.
	seen := func(account string) bool {
		t.Helper()
		var n int
		if err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM webhook_deliveries WHERE id = $1", queued[0]).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if !seen(a) || seen(other) {
		t.Errorf("delivery seen by its account: %v, by another: %v", seen(a), seen(other))
	}
	if _, err := s.WebhookDeliveries(ctx, other, id, 10); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another account's deliveries, once queued: %v", err)
	}
	// Nor can it queue one for this account's webhook under its own.
	if err := s.inAccount(ctx, other, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO webhook_deliveries (account_id, endpoint_id, event_type, payload, created_at, next_attempt_at)
			VALUES ($1, $2, 'webhook.test', '{}', $3, $3)`, other, id, t0)
		return err
	}); err == nil {
		t.Error("another account queued a delivery to this account's webhook")
	}

	// What the collector writes of an attempt reads back.
	if _, err := db.Exec(ctx, `UPDATE webhook_deliveries SET attempts = 1, last_attempt_at = $2, last_status = 500,
		last_failure = 'http_status', next_attempt_at = NULL, abandoned_at = $2 WHERE id = $1`, queued[2], t1); err != nil {
		t.Fatal(err)
	}
	if ds, err = s.WebhookDeliveries(ctx, a, id, 1); err != nil || len(ds) != 1 {
		t.Fatalf("deliveries after an attempt: %+v, %v", ds, err)
	}
	if ds[0].LastStatus != 500 || ds[0].LastFailure != "http_status" ||
		!ds[0].AbandonedAt.Equal(t1.Truncate(time.Microsecond)) || !ds[0].NextAttemptAt.IsZero() || ds[0].Attempts != 1 {
		t.Errorf("attempted: %+v", ds[0])
	}

	// Deleted with its deliveries.
	if err := s.DeleteWebhook(ctx, a, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Webhook(ctx, a, id); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
	var n int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM webhook_deliveries WHERE endpoint_id = $1", id).Scan(&n); err != nil || n != 0 {
		t.Errorf("deliveries left: %d, %v", n, err)
	}
	if err := s.DeleteWebhook(ctx, a, id); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}

// TestWebhooksCap: an account has at most api.MaxWebhooks webhooks; another account
// has its own.
func TestWebhooksCap(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	a, err := s.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w := api.Webhook{URL: "https://example.com/hook", Events: []string{api.EventTripCompleted}}
	for i := range api.MaxWebhooks {
		if _, err := s.CreateWebhook(ctx, a, w, fmt.Sprintf("whsec_%d", i), t0.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateWebhook(ctx, a, w, "whsec_more", t0); !errors.Is(err, api.ErrTooManyWebhooks) {
		t.Errorf("beyond the cap: %v", err)
	}
	if ws, err := s.Webhooks(ctx, a); err != nil || len(ws) != api.MaxWebhooks || !ws[0].CreatedAt.Equal(t0) {
		t.Errorf("list: %d, %v", len(ws), err)
	}
	b, err := s.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWebhook(ctx, b, w, "whsec_b", t0); err != nil {
		t.Errorf("another account: %v", err)
	}
}
