package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/webhook"
	"runsten/internal/webhook/sender"
)

func newWebhook(t *testing.T, s *Store, account, url, secret string, at time.Time) api.Webhook {
	t.Helper()
	w, err := s.CreateWebhook(context.Background(), account, api.Webhook{URL: url, Events: []string{api.EventTripCompleted}}, secret, at)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func queueTest(ctx context.Context, t *testing.T, s *Store, account, id string, at time.Time) string {
	t.Helper()
	d, err := s.QueueWebhookTest(ctx, account, id, []byte(`{"type":"webhook.test"}`), at)
	if err != nil {
		t.Fatal(err)
	}
	return d.ID
}

func dues(t *testing.T, s *Store, at time.Time, skipAccounts, skipEndpoints []string) []string {
	t.Helper()
	ds, err := s.DueWebhooks(context.Background(), at, skipAccounts, skipEndpoints, 10)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range ds {
		out = append(out, d.EndpointID)
	}
	return out
}

// TestWebhookQueue: the addresses due across the accounts, the oldest first, those
// skipped and disabled left out; a claim takes the oldest delivery once, with the
// secrets that sign it, and holds it for its lease; an attempt recorded moves it on.
func TestWebhookQueue(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	wa := newWebhook(t, s, a, "https://a.example.com/hook", "whsec_YQ==", t0)
	wb := newWebhook(t, s, b, "https://b.example.com/hook", "whsec_Yg==", t0)
	off := newWebhook(t, s, b, "https://off.example.com/hook", "whsec_Yw==", t0)
	first := queueTest(ctx, t, s, a, wa.ID, t0.Add(2*time.Minute))
	second := queueTest(ctx, t, s, a, wa.ID, t0.Add(3*time.Minute))
	queueTest(ctx, t, s, b, wb.ID, t0.Add(time.Minute))
	queueTest(ctx, t, s, b, off.ID, t0)
	no := false
	if err := s.UpdateWebhook(ctx, b, off.ID, api.WebhookChange{Enabled: &no}, t0); err != nil {
		t.Fatal(err)
	}

	now := t0.Add(5 * time.Minute)
	if got := dues(t, s, t0.Add(90*time.Second), nil, nil); !slices.Equal(got, []string{wb.ID}) {
		t.Errorf("due at 1m30: %v", got)
	}
	if got := dues(t, s, now, nil, nil); !slices.Equal(got, []string{wb.ID, wa.ID}) {
		t.Errorf("due: %v, want b's then a's", got)
	}
	if got := dues(t, s, now, []string{b}, nil); !slices.Equal(got, []string{wa.ID}) {
		t.Errorf("b skipped: %v", got)
	}
	if got := dues(t, s, now, nil, []string{wa.ID}); !slices.Equal(got, []string{wb.ID}) {
		t.Errorf("a's address skipped: %v", got)
	}

	// A rotation: the previous secret signs while it is valid.
	if _, err := s.RotateWebhookSecret(ctx, a, wa.ID, "whsec_ZA==", t0, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	d, ok, err := s.ClaimWebhookDelivery(ctx, a, wa.ID, now, now.Add(sender.Lease))
	if err != nil || !ok {
		t.Fatalf("claim: %v, %v", ok, err)
	}
	if d.ID != first || d.AccountID != a || d.EndpointID != wa.ID || d.URL != wa.URL || d.Attempts != 0 ||
		!slices.Equal(d.Secrets, []string{"whsec_ZA==", "whsec_YQ=="}) || string(d.Payload) != `{"type": "webhook.test"}` {
		t.Fatalf("claimed %+v", d)
	}
	// Held: the next claim takes the second; the third finds none.
	if d2, ok, err := s.ClaimWebhookDelivery(ctx, a, wa.ID, now, now.Add(sender.Lease)); err != nil || !ok || d2.ID != second {
		t.Fatalf("second claim %+v, %v, %v", d2, ok, err)
	}
	if _, ok, err := s.ClaimWebhookDelivery(ctx, a, wa.ID, now, now.Add(sender.Lease)); err != nil || ok {
		t.Fatalf("third claim: %v, %v", ok, err)
	}
	// After their lease, the deliveries whose attempt was never recorded are due again
	// (both held until the same time: either first), the previous secret no longer
	// signing.
	later := now.Add(2 * time.Hour)
	if d3, ok, err := s.ClaimWebhookDelivery(ctx, a, wa.ID, later, later.Add(sender.Lease)); err != nil || !ok ||
		(d3.ID != first && d3.ID != second) || !slices.Equal(d3.Secrets, []string{"whsec_ZA=="}) {
		t.Fatalf("after the lease %+v, %v, %v", d3, ok, err)
	}
	// Another account's address is not claimed.
	if _, ok, err := s.ClaimWebhookDelivery(ctx, a, wb.ID, later, later); err != nil || ok {
		t.Errorf("b's address claimed in a: %v, %v", ok, err)
	}
	// A disabled address's deliveries are not claimed.
	if _, ok, err := s.ClaimWebhookDelivery(ctx, b, off.ID, later, later); err != nil || ok {
		t.Errorf("disabled address claimed: %v, %v", ok, err)
	}

	// Failed, then delivered.
	if reason, err := s.RecordWebhookAttempt(ctx, d, sender.Result{
		At: now, Status: 503, Fail: webhook.FailHTTPStatus, Next: now.Add(time.Minute), FailingSince: now.Add(-webhook.FailingFor),
	}); err != nil || reason != "" {
		t.Fatalf("failure: %q, %v", reason, err)
	}
	got := lastDeliveryByID(t, s, a, wa.ID, first)
	if got.Attempts != 1 || got.LastStatus != 503 || got.LastFailure != webhook.FailHTTPStatus || !got.NextAttemptAt.Equal(now.Add(time.Minute)) ||
		!got.LastAttemptAt.Equal(now) || !got.DeliveredAt.IsZero() {
		t.Fatalf("after a failure %+v", got)
	}
	if since := failingSince(t, s, a, wa.ID); !since.Equal(now) {
		t.Errorf("failing since %v", since)
	}
	d.Attempts = 1
	if reason, err := s.RecordWebhookAttempt(ctx, d, sender.Result{At: later, Status: 200, FailingSince: later.Add(-webhook.FailingFor)}); err != nil || reason != "" {
		t.Fatalf("delivered: %q, %v", reason, err)
	}
	got = lastDeliveryByID(t, s, a, wa.ID, first)
	if got.Attempts != 2 || got.LastStatus != 200 || got.LastFailure != "" || !got.NextAttemptAt.IsZero() || !got.DeliveredAt.Equal(later) {
		t.Fatalf("delivered %+v", got)
	}
	if since := failingSince(t, s, a, wa.ID); !since.IsZero() {
		t.Errorf("failing since %v after a success", since)
	}
	// The last attempt failed: abandoned.
	if _, err := s.RecordWebhookAttempt(ctx, sender.Delivery{AccountID: a, ID: second, EndpointID: wa.ID}, sender.Result{
		At: later, Fail: webhook.FailTimeout, FailingSince: later.Add(-webhook.FailingFor),
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDeliveryByID(t, s, a, wa.ID, second); !got.AbandonedAt.Equal(later) || !got.NextAttemptAt.IsZero() ||
		got.LastFailure != webhook.FailTimeout || got.LastStatus != 0 {
		t.Errorf("abandoned %+v", got)
	}
}

// TestWebhookDisabled: an address that answers 410, or has failed every attempt for
// FailingFor, is disabled, its deliveries pending abandoned; enabled again, or given
// another URL, its failures start afresh.
func TestWebhookDisabled(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	failing := newWebhook(t, s, a, "https://a.example.com/hook", "whsec_YQ==", t0)
	gone := newWebhook(t, s, a, "https://b.example.com/hook", "whsec_Yg==", t0)
	fail := func(w api.Webhook, at time.Time, isGone bool) string {
		t.Helper()
		id := queueTest(ctx, t, s, a, w.ID, at)
		queueTest(ctx, t, s, a, w.ID, at) // pending behind it
		reason, err := s.RecordWebhookAttempt(ctx, sender.Delivery{AccountID: a, ID: id, EndpointID: w.ID, URL: w.URL}, sender.Result{
			At: at, Status: 500, Fail: webhook.FailHTTPStatus, Next: at.Add(time.Minute), Gone: isGone,
			FailingSince: at.Add(-webhook.FailingFor),
		})
		if err != nil {
			t.Fatal(err)
		}
		return reason
	}
	if r := fail(failing, t0, false); r != "" {
		t.Fatalf("first failure disabled: %q", r)
	}
	if r := fail(failing, t0.Add(webhook.FailingFor-time.Minute), false); r != "" {
		t.Fatalf("disabled before FailingFor: %q", r)
	}
	at := t0.Add(webhook.FailingFor)
	if r := fail(failing, at, false); r != api.DisabledFailing {
		t.Fatalf("after FailingFor: %q", r)
	}
	w, err := s.Webhook(ctx, a, failing.ID)
	if err != nil || w.DisabledReason != api.DisabledFailing || !w.DisabledAt.Equal(at) {
		t.Fatalf("disabled %+v, %v", w, err)
	}
	if n := pending(t, s, a, failing.ID); n != 0 {
		t.Errorf("%d deliveries still pending to a disabled address", n)
	}
	// Enabled again: its failures start afresh.
	yes := true
	if err := s.UpdateWebhook(ctx, a, failing.ID, api.WebhookChange{Enabled: &yes}, at); err != nil {
		t.Fatal(err)
	}
	if since := failingSince(t, s, a, failing.ID); !since.IsZero() {
		t.Errorf("failing since %v once enabled", since)
	}
	if r := fail(failing, at.Add(time.Hour), false); r != "" {
		t.Errorf("enabled again, disabled at once: %q", r)
	}
	// Another URL: the same.
	u := "https://c.example.com/hook"
	if err := s.UpdateWebhook(ctx, a, failing.ID, api.WebhookChange{URL: &u}, at); err != nil {
		t.Fatal(err)
	}
	if since := failingSince(t, s, a, failing.ID); !since.IsZero() {
		t.Errorf("failing since %v with another URL", since)
	}
	// An attempt to the former URL, claimed before the change, leaves the new one as it is.
	if r := fail(failing, at.Add(2*time.Hour), true); r != "" {
		t.Errorf("the former URL's 410 disabled the new one: %q", r)
	}
	if since := failingSince(t, s, a, failing.ID); !since.IsZero() {
		t.Errorf("the former URL's failure counts against the new one since %v", since)
	}

	if r := fail(gone, t0, true); r != api.DisabledGone {
		t.Fatalf("410: %q", r)
	}
	if n := pending(t, s, a, gone.ID); n != 0 {
		t.Errorf("%d deliveries still pending to a gone address", n)
	}
}

// TestWebhookAbandonAndPurge: deliveries held past MaxAge are abandoned, those ended
// before the retention deleted, across the accounts.
func TestWebhookAbandonAndPurge(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	wa := newWebhook(t, s, a, "https://a.example.com/hook", "whsec_YQ==", t0)
	wb := newWebhook(t, s, b, "https://b.example.com/hook", "whsec_Yg==", t0)
	old := queueTest(ctx, t, s, a, wa.ID, t0)
	queueTest(ctx, t, s, a, wa.ID, t0.Add(time.Hour))
	delivered := queueTest(ctx, t, s, b, wb.ID, t0)
	if _, err := s.RecordWebhookAttempt(ctx, sender.Delivery{AccountID: b, ID: delivered, EndpointID: wb.ID},
		sender.Result{At: t0.Add(time.Minute), Status: 204}); err != nil {
		t.Fatal(err)
	}

	at := t0.Add(webhook.MaxAge + time.Minute)
	if n, err := s.AbandonWebhookDeliveries(ctx, at.Add(-webhook.MaxAge), at); err != nil || n != 1 {
		t.Fatalf("abandoned %d, %v", n, err)
	}
	if got := lastDeliveryByID(t, s, a, wa.ID, old); !got.AbandonedAt.Equal(at) || !got.NextAttemptAt.IsZero() {
		t.Errorf("held too long %+v", got)
	}
	if n := pending(t, s, a, wa.ID); n != 1 {
		t.Errorf("%d pending, want the recent one", n)
	}
	if n, err := s.PurgeWebhookDeliveries(ctx, t0.Add(2*time.Minute)); err != nil || n != 1 {
		t.Fatalf("purged %d, %v: want b's delivered", n, err)
	}
	if n, err := s.PurgeWebhookDeliveries(ctx, at.Add(time.Minute)); err != nil || n != 1 {
		t.Fatalf("purged %d, %v: want a's abandoned", n, err)
	}
}

func lastDeliveryByID(t *testing.T, s *Store, account, endpoint, id string) api.WebhookDelivery {
	t.Helper()
	ds, err := s.WebhookDeliveries(context.Background(), account, endpoint, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("delivery %s not found", id)
	return api.WebhookDelivery{}
}

func pending(t *testing.T, s *Store, account, endpoint string) int {
	t.Helper()
	ds, err := s.WebhookDeliveries(context.Background(), account, endpoint, 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range ds {
		if !d.NextAttemptAt.IsZero() {
			n++
		}
	}
	return n
}

func failingSince(t *testing.T, s *Store, account, endpoint string) time.Time {
	t.Helper()
	var since *time.Time
	if err := s.inAccount(context.Background(), account, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "SELECT failing_since FROM webhook_endpoints WHERE id = $1", endpoint).Scan(&since)
	}); err != nil {
		t.Fatal(err)
	}
	return utcOrZero(since)
}
