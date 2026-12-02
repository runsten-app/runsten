package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/catalog"
	"runsten/internal/core"
	"runsten/internal/derive"
	"runsten/internal/oauth"
	"runsten/internal/platform/clock"
	"runsten/internal/platform/secretbox"
	"runsten/internal/store"
	"runsten/internal/webhook"
	"runsten/internal/webhook/sender"
)

// testDatabase creates an empty database on the RUNSTEN_TEST_DATABASE_URL server, as the
// store's tests do; skipped without it.
func testDatabase(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("RUNSTEN_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("RUNSTEN_TEST_DATABASE_URL missing (task db-up)")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "runsten_test_" + hex.EncodeToString(b)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = conn.Close(ctx)
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// TestReleaseOnStore: on the store, with the collector's api.Server, a trip and a charge
// settled after the first cursor are queued once for the webhook that wants them, their
// data the API's objects; the sender then posts them, signed with the webhook's secret.
func TestReleaseOnStore(t *testing.T) {
	dbURL := testDatabase(t)
	ctx := context.Background()
	if _, err := store.Migrate(ctx, dbURL); err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dbURL, box)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	account, err := st.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := st.SaveConnection(ctx, account, oauth.Credentials{AccessToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	vehicle, err := st.AddVehicle(ctx, account, conn, "YV1AAAAAAAAAAAAA1")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	clk := clock.NewManual(t0.Add(24 * time.Hour))
	log := slog.New(slog.DiscardHandler)
	objects := eventServer(st, derive.New(st, normalizers(), core.DefaultParams(), nil, log), cat, true, clk, log)
	r := releaser{st: st, objects: objects, clk: clk, log: log}

	if err := st.SaveDerivation(ctx, account, vehicle, time.Time{}, core.Result{Cursor: core.Cursor{Settled: t0, From: t0}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Release(ctx, account, vehicle, false); err != nil { // the first cursor
		t.Fatal(err)
	}
	w, err := st.CreateWebhook(ctx, account, api.Webhook{
		URL:    "https://hooks.example.com",
		Events: []string{api.EventTripCompleted, api.EventChargeCompleted},
	}, secret, t0)
	if err != nil {
		t.Fatal(err)
	}
	// A place with its tariff and a rule: the objects carry a cost and a purpose.
	home := core.Position{Lat: 45.7797, Lon: 4.927}
	if _, err := st.CreatePlace(ctx, account, core.Place{
		Name: "Home", Position: home, RadiusM: 100,
		Tariff: []core.TariffVersion{{ValidFrom: core.Date{Year: 2026, Month: time.January, Day: 1}, PricePerKWh: 0.25}},
		Rule:   core.Value[core.PurposeRule]{V: core.PurposeRule{Purpose: core.PurposeCommute, Scope: core.ScopeEnd}, OK: true},
	}); err != nil {
		t.Fatal(err)
	}
	eur, _ := core.CurrencyOf("EUR")
	if err := st.SetCurrency(ctx, account, eur); err != nil {
		t.Fatal(err)
	}
	trip, charge := t0.Add(time.Hour), t0.Add(2*time.Hour)
	some := func(v float64) core.Value[float64] { return core.Value[float64]{V: v, OK: true} }
	res := core.Result{
		Trips: []core.Trip{{
			DetectedAt: trip, Start: core.Bounds{After: trip.Add(-30 * time.Minute), Before: trip.Add(-29 * time.Minute)},
			End:             core.Bounds{After: trip.Add(-time.Minute), Before: trip},
			StartOdometerKm: some(1000), EndOdometerKm: some(1020), DistanceKm: some(20), StartSoC: some(80), EndSoC: some(76),
			From:    core.Value[core.Position]{V: core.Position{Lat: 45.764, Lon: 4.8357}, OK: true},
			To:      core.Value[core.Position]{V: home, OK: true},
			Sources: []string{"volvo"},
		}},
		Charges: []core.Charge{{
			DetectedAt: charge, Start: core.Bounds{After: charge.Add(-time.Hour), Before: charge.Add(-59 * time.Minute)},
			End:      core.Bounds{After: charge.Add(-time.Minute), Before: charge},
			Type:     core.Value[core.ChargeType]{V: core.AC, OK: true},
			StartSoC: some(76), EndSoC: some(90), EnergySoCKWh: some(11.2), Sources: []string{"volvo"},
			Position: core.Value[core.Position]{V: home, OK: true},
		}},
		Cursor: core.Cursor{Settled: t0.Add(3 * time.Hour), From: t0.Add(3 * time.Hour)},
	}
	if err := st.SaveDerivation(ctx, account, vehicle, t0, res); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second finds nothing new
		if err := r.Release(ctx, account, vehicle, false); err != nil {
			t.Fatal(err)
		}
	}

	db, err := pgx.Connect(ctx, dbURL) // the owner, outside RLS
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close(ctx) }()
	rows, err := db.Query(ctx, "SELECT endpoint_id::text, event_type, payload FROM webhook_deliveries ORDER BY event_type DESC")
	if err != nil {
		t.Fatal(err)
	}
	type delivery struct {
		Endpoint, Type string
		Payload        []byte
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[delivery])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("queued %d deliveries, want a trip and a charge", len(got))
	}
	for i, want := range []struct {
		event string
		at    time.Time
		key   string
		has   string
		obj   func(context.Context, string, string, time.Time) (json.RawMessage, error)
	}{
		{api.EventTripCompleted, trip, "trip", `"purpose":"commute"`, objects.TripObject},
		{api.EventChargeCompleted, charge, "charge", `"cost":{`, objects.ChargeObject},
	} {
		d := got[i]
		var env struct {
			Type      string                     `json:"type"`
			Timestamp string                     `json:"timestamp"`
			Data      map[string]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(d.Payload, &env); err != nil {
			t.Fatal(err)
		}
		o, err := want.obj(ctx, account, vehicle, want.at)
		if err != nil {
			t.Fatal(err)
		}
		var obj, sent any
		if err := json.Unmarshal(o, &obj); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Data[want.key], &sent); err != nil {
			t.Fatal(err)
		}
		if d.Endpoint != w.ID || d.Type != want.event || env.Type != want.event || env.Timestamp != "2026-12-01T06:00:00Z" ||
			string(env.Data["vehicle_id"]) != `"`+vehicle+`"` || !jsonEqual(obj, sent) || !bytes.Contains(o, []byte(want.has)) {
			t.Errorf("%s: %s\nobject: %s", want.event, d.Payload, o)
		}
	}

	// The sender posts both, signed, and records them delivered.
	type received struct {
		id   string
		body []byte
	}
	var mu sync.Mutex
	var posted []received
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ts, _ := strconv.ParseInt(r.Header.Get(webhook.HeaderTimestamp), 10, 64)
		want, _ := webhook.Sign([]string{secret}, r.Header.Get(webhook.HeaderID), time.Unix(ts, 0), body)
		if r.Header.Get(webhook.HeaderSignature) != want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		posted = append(posted, received{r.Header.Get(webhook.HeaderID), body})
		mu.Unlock()
	}))
	defer srv.Close()
	if err := st.UpdateWebhook(ctx, account, w.ID, api.WebhookChange{URL: &srv.URL}, t0); err != nil {
		t.Fatal(err)
	}
	hooks := sender.New(st, nil, clk, "test", false, log)
	hooks.Pass(ctx)
	hooks.Wait()
	ds, err := st.WebhookDeliveries(ctx, account, w.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(posted) != 2 || len(ds) != 2 {
		t.Fatalf("posted %d, deliveries %+v", len(posted), ds)
	}
	for _, d := range ds {
		if !d.DeliveredAt.Equal(clk.Now()) || d.Attempts != 1 || d.LastStatus != http.StatusOK {
			t.Errorf("delivery %+v", d)
		}
		if !slices.ContainsFunc(posted, func(p received) bool { return p.id == d.ID }) {
			t.Errorf("delivery %s not posted under its id", d.ID)
		}
	}
	for _, p := range posted { // the payloads as queued
		if !slices.ContainsFunc(got, func(q delivery) bool { return jsonEqual(mustJSON(t, p.body), mustJSON(t, q.Payload)) }) {
			t.Errorf("posted %s", p.body)
		}
	}
}

// recordedEvents records what the broker is handed.
type recordedEvents struct{ got []string }

func (r *recordedEvents) PublishEvent(_ context.Context, _, vehicleID, kind string, data []byte) error {
	r.got = append(r.got, vehicleID+" "+kind+" "+string(data))
	return nil
}

// TestReleaseToBrokerOnStore: an account with a broker and no webhook gets its first
// cursor, then its settled trip handed to the broker as the API's object, once, and
// after the cursor moved; a withheld account gets nothing, its cursor moving as well.
func TestReleaseToBrokerOnStore(t *testing.T) {
	dbURL := testDatabase(t)
	ctx := context.Background()
	if _, err := store.Migrate(ctx, dbURL); err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dbURL, box)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	clk := clock.NewManual(t0.Add(24 * time.Hour))
	log := slog.New(slog.DiscardHandler)
	objects := eventServer(st, derive.New(st, normalizers(), core.DefaultParams(), nil, log), cat, false, clk, log)
	db, err := pgx.Connect(ctx, dbURL) // the owner, outside RLS
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close(ctx) }()

	trip := t0.Add(time.Hour)
	some := func(v float64) core.Value[float64] { return core.Value[float64]{V: v, OK: true} }
	settle := func(account, vehicle string, from time.Time, res core.Result) {
		t.Helper()
		if err := st.SaveDerivation(ctx, account, vehicle, from, res); err != nil {
			t.Fatal(err)
		}
	}
	for _, withheld := range []bool{false, true} {
		account, err := st.CreateAccount(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := st.SaveConnection(ctx, account, oauth.Credentials{AccessToken: "token"})
		if err != nil {
			t.Fatal(err)
		}
		vehicle, err := st.AddVehicle(ctx, account, conn, "YV1AAAAAAAAAAAAA"+strconv.Itoa(btoi(withheld)))
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetMQTTBroker(ctx, account, api.MQTTBroker{URL: "mqtt://broker.example.com", TopicPrefix: "runsten", DiscoveryPrefix: "homeassistant"}, t0); err != nil {
			t.Fatal(err)
		}
		sent := &recordedEvents{}
		r := releaser{st: st, objects: objects, mqtt: sent, clk: clk, log: log}

		settle(account, vehicle, time.Time{}, core.Result{Cursor: core.Cursor{Settled: t0, From: t0}})
		if err := r.Release(ctx, account, vehicle, withheld); err != nil { // the first cursor, put by the broker alone
			t.Fatal(err)
		}
		var until time.Time
		if err := db.QueryRow(ctx, "SELECT published_until FROM publish_cursors WHERE vehicle_id = $1", vehicle).Scan(&until); err != nil || !until.Equal(t0) {
			t.Fatalf("first cursor at %v, %v; want %v", until, err, t0)
		}
		settle(account, vehicle, t0, core.Result{
			Trips: []core.Trip{{
				DetectedAt: trip, Start: core.Bounds{After: trip.Add(-30 * time.Minute), Before: trip.Add(-29 * time.Minute)},
				End:             core.Bounds{After: trip.Add(-time.Minute), Before: trip},
				StartOdometerKm: some(1000), EndOdometerKm: some(1020), DistanceKm: some(20),
				From:    core.Value[core.Position]{V: core.Position{Lat: 45.764, Lon: 4.8357}, OK: true},
				Sources: []string{"volvo"},
			}},
			Cursor: core.Cursor{Settled: t0.Add(2 * time.Hour), From: t0.Add(2 * time.Hour)},
		})
		for range 2 { // the second finds nothing new
			if err := r.Release(ctx, account, vehicle, withheld); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.QueryRow(ctx, "SELECT published_until FROM publish_cursors WHERE vehicle_id = $1", vehicle).Scan(&until); err != nil || !until.Equal(t0.Add(2*time.Hour)) {
			t.Errorf("cursor at %v, %v; want it moved", until, err)
		}
		if withheld {
			if len(sent.got) != 0 {
				t.Errorf("withheld: handed %q", sent.got)
			}
			continue
		}
		o, err := objects.TripObject(ctx, account, vehicle, trip)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"vehicle_id":"` + vehicle + `","trip":` + string(o) + `}`
		if len(sent.got) != 1 || sent.got[0] != vehicle+" trip "+want {
			t.Errorf("handed %q, want one trip: %s", sent.got, want)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// secret is the webhook's, a valid one: whsec_ and a key in base64.
const secret = "whsec_c2VjcmV0IG9mIHRoZSB3ZWJob29r" //nolint:gosec // a test's

func mustJSON(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
