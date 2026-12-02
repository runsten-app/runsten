package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/importer"
)

// TestReleaseEvents: a vehicle's first cursor is put at its settled time, with nothing of
// the past; the derived trips and charges settled since are listed once, the imported
// ones and those not settled yet never; they are queued for the enabled webhooks that
// want their type, and the cursor moves with them; a rebuild sends nothing again; a
// cursor moved meanwhile queues nothing; another account sees none of it.
func TestReleaseEvents(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, v := newVehicle(t, s, "token", "YV1AAAAAAAAAAAAA1")
	at := t0.Add(24 * time.Hour)

	// Never derived: nothing to hand on, no cursor.
	if got, err := s.SettledEvents(ctx, a, v); err != nil || got.Due() || !got.To.IsZero() {
		t.Fatalf("never derived: %+v, %v", got, err)
	}

	// The first derivation: the cursor is put at its settled time, nothing is listed.
	if err := s.SaveDerivation(ctx, a, v, time.Time{}, sampleResult(t0)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveImport(ctx, a, v, []importer.ImportedTrip{importedTrip("aximote", "old", t0.Add(-48*time.Hour))}, nil); err != nil {
		t.Fatal(err)
	}
	first, err := s.SettledEvents(ctx, a, v)
	if err != nil || !first.First || !first.Due() || !first.To.Equal(t0.Add(2*time.Hour)) || len(first.Trips)+len(first.Charges) != 0 {
		t.Fatalf("first: %+v, %v", first, err)
	}
	if _, err := s.ReleaseEvents(ctx, a, v, first, []Released{{Type: api.EventTripCompleted, Payload: []byte(`{}`)}}, at); err == nil {
		t.Error("events released on a first cursor")
	}
	if moved, err := s.ReleaseEvents(ctx, a, v, first, nil, at); err != nil || moved {
		t.Fatal(err)
	}
	if got, err := s.SettledEvents(ctx, a, v); err != nil || got.First || got.Due() || !got.From.Equal(first.To) {
		t.Fatalf("after the first cursor: %+v, %v", got, err)
	}

	// Two webhooks: one wants the trips, the other everything but is disabled.
	trips, err := s.CreateWebhook(ctx, a, api.Webhook{URL: "https://a.example.com", Events: []string{api.EventTripCompleted}}, "whsec_a", at)
	if err != nil {
		t.Fatal(err)
	}
	off, err := s.CreateWebhook(ctx, a, api.Webhook{
		URL:    "https://b.example.com",
		Events: []string{api.EventTripCompleted, api.EventChargeCompleted},
	}, "whsec_b", at)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if err := s.UpdateWebhook(ctx, a, off.ID, api.WebhookChange{Enabled: &disabled}, at); err != nil {
		t.Fatal(err)
	}

	// The next derivation: a trip and a charge settled, a trip after the settled time not.
	next := sampleResult(t0.Add(3 * time.Hour))
	unsettled := next.Trips[0]
	unsettled.DetectedAt = next.Cursor.Settled.Add(time.Minute)
	next.Trips = append(next.Trips, unsettled)
	if err := s.SaveDerivation(ctx, a, v, first.To, next); err != nil {
		t.Fatal(err)
	}
	settled, err := s.SettledEvents(ctx, a, v)
	switch {
	case err != nil:
		t.Fatal(err)
	case settled.First || !settled.Due() || !settled.From.Equal(first.To) || !settled.To.Equal(next.Cursor.Settled):
		t.Fatalf("window: %+v", settled)
	case !slices.Equal(settled.Trips, []time.Time{t0.Add(3 * time.Hour)}) || !slices.Equal(settled.Charges, []time.Time{t0.Add(4 * time.Hour)}):
		t.Fatalf("settled: trips %v, charges %v", settled.Trips, settled.Charges)
	case len(settled.Wanted) != 1 || !settled.Wanted[api.EventTripCompleted]:
		t.Fatalf("wanted: %v (the disabled webhook's count)", settled.Wanted)
	case settled.Broker:
		t.Fatal("a broker, the account has none")
	}
	if err := s.SetMQTTBroker(ctx, a, api.MQTTBroker{URL: "mqtt://broker.example.com", TopicPrefix: "runsten", DiscoveryPrefix: "homeassistant"}, at); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SettledEvents(ctx, a, v); err != nil || !got.Broker {
		t.Fatalf("broker: %+v, %v", got, err)
	}
	if err := s.DeleteMQTTBroker(ctx, a); err != nil {
		t.Fatal(err)
	}
	released := []Released{
		{Type: api.EventTripCompleted, Payload: []byte(`{"type":"trip.completed"}`)},
		{Type: api.EventChargeCompleted, Payload: []byte(`{"type":"charge.completed"}`)},
	}
	// A cursor moved since it was read queues nothing.
	stale := settled
	stale.From = stale.From.Add(-time.Second)
	if moved, err := s.ReleaseEvents(ctx, a, v, stale, released, at); err != nil || moved {
		t.Fatalf("stale cursor: moved %v, %v", moved, err)
	}
	if got := queued(t, s, a); len(got) != 0 {
		t.Fatalf("queued from a stale cursor: %v", got)
	}
	if moved, err := s.ReleaseEvents(ctx, a, v, settled, released, at); err != nil || !moved {
		t.Fatalf("moved %v, %v", moved, err)
	}
	if got := queued(t, s, a); !slices.Equal(got, []string{trips.ID + " " + api.EventTripCompleted + " " + v}) {
		t.Fatalf("queued: %v, want the trip for the enabled webhook", got)
	}
	ds, err := s.WebhookDeliveries(ctx, a, trips.ID, 10)
	if err != nil || len(ds) != 1 || !ds[0].NextAttemptAt.Equal(at) || !ds[0].CreatedAt.Equal(at) || ds[0].Attempts != 0 {
		t.Fatalf("delivery: %+v, %v", ds, err)
	}
	if got, err := s.SettledEvents(ctx, a, v); err != nil || got.Due() || !got.From.Equal(next.Cursor.Settled) {
		t.Fatalf("after the release: %+v, %v", got, err)
	}

	// A rebuild derives everything again, the cursor keeps it from being sent again.
	rebuilt := sampleResult(t0)
	rebuilt.Trips = append(rebuilt.Trips, next.Trips[0])
	rebuilt.Charges = append(rebuilt.Charges, next.Charges...)
	rebuilt.Cursor = next.Cursor
	if err := s.SaveDerivation(ctx, a, v, time.Time{}, rebuilt); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SettledEvents(ctx, a, v); err != nil || got.Due() {
		t.Fatalf("after a rebuild: %+v, %v", got, err)
	}

	// Another account sees no cursor.
	other, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	var n int
	if err := s.inAccount(ctx, other, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM publish_cursors").Scan(&n)
	}); err != nil || n != 0 {
		t.Errorf("another account sees %d cursors, %v", n, err)
	}
}

// queued lists the account's deliveries of events: their webhook, type and vehicle.
func queued(t *testing.T, s *Store, accountID string) []string {
	t.Helper()
	var out []string
	err := s.inAccount(context.Background(), accountID, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(), `SELECT endpoint_id::text || ' ' || event_type || ' ' || vehicle_id::text, payload
			FROM webhook_deliveries WHERE vehicle_id IS NOT NULL ORDER BY created_at, event_type`)
		if err != nil {
			return err
		}
		var row string
		var payload json.RawMessage
		_, err = pgx.ForEachRow(rows, []any{&row, &payload}, func() error {
			out = append(out, row)
			return nil
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
