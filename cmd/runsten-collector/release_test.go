package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"runsten/internal/api"
	"runsten/internal/platform/clock"
	"runsten/internal/store"
)

// fakeReleaseStore gives settled and records what is released, or fails as told.
type fakeReleaseStore struct {
	settled  store.Settled
	readErr  error
	released [][]store.Released
	at       []time.Time
	stale    bool // another collector moved the cursor first
}

func (f *fakeReleaseStore) SettledEvents(context.Context, string, string) (store.Settled, error) {
	return f.settled, f.readErr
}

func (f *fakeReleaseStore) ReleaseEvents(_ context.Context, _, _ string, s store.Settled, events []store.Released, at time.Time) (bool, error) {
	if !s.Due() {
		return false, errors.New("released while not due")
	}
	f.released = append(f.released, events)
	f.at = append(f.at, at)
	return !s.First && !f.stale, nil
}

// fakeObjects renders an event as its kind and time, hides those in hidden, and fails
// as told.
type fakeObjects struct {
	hidden map[time.Time]bool
	err    error
}

func (f fakeObjects) render(kind string, at time.Time) (json.RawMessage, error) {
	if f.hidden[at] {
		return nil, api.ErrNotFound
	}
	if f.err != nil {
		return nil, f.err
	}
	return json.Marshal(map[string]string{"kind": kind, "id": at.Format(time.RFC3339)})
}

func (f fakeObjects) TripObject(_ context.Context, _, _ string, at time.Time) (json.RawMessage, error) {
	return f.render("trip", at)
}

func (f fakeObjects) ChargeObject(_ context.Context, _, _ string, at time.Time) (json.RawMessage, error) {
	return f.render("charge", at)
}

// fakeBroker records the events handed to the broker, in the order of the store's
// release: it says whether the cursor had moved by then.
type fakeBroker struct {
	st    *fakeReleaseStore
	got   []string
	moved []bool
	err   error
}

func (f *fakeBroker) PublishEvent(_ context.Context, account, vehicle, kind string, data []byte) error {
	f.got = append(f.got, account+" "+vehicle+" "+kind+" "+string(data))
	f.moved = append(f.moved, len(f.st.released) > 0)
	return f.err
}

// TestReleaseToBroker: the account's broker gets the data of each trip and charge
// settled, with or without webhooks, once the cursor has moved; nothing when withheld,
// without a broker, on a first cursor, or when the cursor does not move; the API's hidden
// events are passed over; a failure of the broker is reported, the cursor moved.
func TestReleaseToBroker(t *testing.T) {
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t1, t2, t3 := now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour)
	window := store.Settled{
		From: now.Add(-4 * time.Hour), To: now.Add(-30 * time.Minute),
		Trips: []time.Time{t1, t3}, Charges: []time.Time{t2}, Broker: true, // no webhook wants anything
	}
	run := func(settled store.Settled, objects fakeObjects, withheld bool, brokerErr error) (*fakeReleaseStore, *fakeBroker, error) {
		st := &fakeReleaseStore{settled: settled}
		b := &fakeBroker{st: st, err: brokerErr}
		r := releaser{st: st, objects: objects, mqtt: b, clk: clock.NewManual(now), log: slog.New(slog.DiscardHandler)}
		return st, b, r.Release(context.Background(), "a", "v", withheld)
	}

	st, b, err := run(window, fakeObjects{hidden: map[time.Time]bool{t3: true}}, false, nil)
	want := []string{
		`a v trip {"vehicle_id":"v","trip":{"id":"2026-12-01T05:00:00Z","kind":"trip"}}`,
		`a v charge {"vehicle_id":"v","charge":{"id":"2026-12-01T06:00:00Z","kind":"charge"}}`,
	}
	if err != nil || !slices.Equal(b.got, want) || !slices.Equal(b.moved, []bool{true, true}) ||
		len(st.released) != 1 || len(st.released[0]) != 0 {
		t.Errorf("broker got %q (cursor moved first: %v), queued %v, %v; want %q and nothing queued", b.got, b.moved, st.released, err, want)
	}
	// With webhooks wanting trips: both are served.
	both := window
	both.Wanted = map[string]bool{api.EventTripCompleted: true}
	if st, b, err := run(both, fakeObjects{}, false, nil); err != nil || len(b.got) != 3 || len(st.released[0]) != 2 {
		t.Errorf("webhooks and broker: %q, %v, %v", b.got, st.released, err)
	}
	for name, tc := range map[string]struct {
		settled  store.Settled
		withheld bool
	}{
		"withheld":  {window, true},
		"no broker": {store.Settled{From: window.From, To: window.To, Trips: window.Trips}, false},
		"first":     {store.Settled{First: true, To: window.To, Broker: true}, false},
	} {
		if st, b, err := run(tc.settled, fakeObjects{err: errors.New("not called")}, tc.withheld, nil); err != nil ||
			len(b.got) != 0 || len(st.released) != 1 {
			t.Errorf("%s: %q, %v, %v: want the cursor moved, nothing sent", name, b.got, st.released, err)
		}
	}
	// Another collector moved the cursor first: the events are its own, none sent twice.
	stale := &fakeReleaseStore{settled: window, stale: true}
	sb := &fakeBroker{st: stale}
	r := releaser{st: stale, objects: fakeObjects{}, mqtt: sb, clk: clock.NewManual(now), log: slog.New(slog.DiscardHandler)}
	if err := r.Release(context.Background(), "a", "v", false); err != nil || len(sb.got) != 0 {
		t.Errorf("stale cursor: broker got %q, %v", sb.got, err)
	}
	// A failure of the store hands nothing to the broker.
	if _, b, err := run(window, fakeObjects{err: errors.New("database unavailable")}, false, nil); err == nil || len(b.got) != 0 {
		t.Errorf("object failed: %q, %v", b.got, err)
	}
	// A failure of the broker: reported, the others still handed, the cursor moved.
	if st, b, err := run(window, fakeObjects{}, false, errors.New("down")); err == nil || len(b.got) != 3 || len(st.released) != 1 {
		t.Errorf("broker failed: %q, %v, %v", b.got, st.released, err)
	}
}

// TestRelease: the settled trips and charges wanted are queued in Standard Webhooks'
// envelope around the API's object, at the collector's time; those the API hides are
// passed over; a withheld account, or one whose webhooks want nothing, moves its cursor
// without queuing; a cursor not due is left alone; a failure releases nothing.
func TestRelease(t *testing.T) {
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	t1, t2, t3 := now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour)
	window := store.Settled{
		From: now.Add(-4 * time.Hour), To: now.Add(-30 * time.Minute),
		Trips: []time.Time{t1, t3}, Charges: []time.Time{t2},
		Wanted: map[string]bool{api.EventTripCompleted: true, api.EventChargeCompleted: true},
	}
	run := func(t *testing.T, settled store.Settled, objects fakeObjects, withheld bool) (*fakeReleaseStore, error) {
		t.Helper()
		st := &fakeReleaseStore{settled: settled}
		r := releaser{st: st, objects: objects, clk: clock.NewManual(now), log: slog.New(slog.DiscardHandler)}
		return st, r.Release(context.Background(), "a", "v", withheld)
	}

	st, err := run(t, window, fakeObjects{hidden: map[time.Time]bool{t3: true}}, false)
	if err != nil || len(st.released) != 1 || !st.at[0].Equal(now) {
		t.Fatalf("released %v at %v, %v", st.released, st.at, err)
	}
	var got []string
	for _, e := range st.released[0] {
		var env struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Data      struct {
				VehicleID string          `json:"vehicle_id"`
				Trip      json.RawMessage `json:"trip"`
				Charge    json.RawMessage `json:"charge"`
			} `json:"data"`
		}
		if err := json.Unmarshal(e.Payload, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != e.Type || env.Timestamp != "2026-12-01T08:00:00Z" || env.Data.VehicleID != "v" {
			t.Errorf("envelope: %s", e.Payload)
		}
		got = append(got, e.Type+" "+string(env.Data.Trip)+string(env.Data.Charge))
	}
	want := []string{
		`trip.completed {"id":"2026-12-01T05:00:00Z","kind":"trip"}`,
		`charge.completed {"id":"2026-12-01T06:00:00Z","kind":"charge"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("released:\n%v\nwant (the hidden trip passed over):\n%v", got, want)
	}

	// Only what the webhooks want.
	trips := window
	trips.Wanted = map[string]bool{api.EventTripCompleted: true}
	if st, err := run(t, trips, fakeObjects{}, false); err != nil || len(st.released) != 1 || len(st.released[0]) != 2 ||
		st.released[0][0].Type != api.EventTripCompleted || st.released[0][1].Type != api.EventTripCompleted {
		t.Errorf("trips only: %v, %v", st.released, err)
	}
	for name, tc := range map[string]struct {
		settled  store.Settled
		withheld bool
	}{
		"withheld":    {window, true},
		"none wanted": {store.Settled{From: window.From, To: window.To, Trips: window.Trips}, false},
		"first":       {store.Settled{First: true, To: window.To}, false},
	} {
		if st, err := run(t, tc.settled, fakeObjects{err: errors.New("not called")}, tc.withheld); err != nil ||
			len(st.released) != 1 || len(st.released[0]) != 0 {
			t.Errorf("%s: %v, %v: want the cursor moved, nothing queued", name, st.released, err)
		}
	}
	// Not due: the store is not asked.
	if st, err := run(t, store.Settled{From: window.To, To: window.To}, fakeObjects{}, false); err != nil || len(st.released) != 0 {
		t.Errorf("not due: %v, %v", st.released, err)
	}
	// A failure of an object, or of the store, releases nothing.
	if st, err := run(t, window, fakeObjects{err: errors.New("database unavailable")}, false); err == nil || len(st.released) != 0 {
		t.Errorf("object failed: %v, %v", st.released, err)
	}
	st = &fakeReleaseStore{readErr: errors.New("database unavailable")}
	r := releaser{st: st, objects: fakeObjects{}, clk: clock.NewManual(now), log: slog.New(slog.DiscardHandler)}
	if err := r.Release(context.Background(), "a", "v", false); err == nil || len(st.released) != 0 {
		t.Errorf("store failed: %v, %v", st.released, err)
	}
}
