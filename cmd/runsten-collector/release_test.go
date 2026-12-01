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
}

func (f *fakeReleaseStore) SettledEvents(context.Context, string, string) (store.Settled, error) {
	return f.settled, f.readErr
}

func (f *fakeReleaseStore) ReleaseEvents(_ context.Context, _, _ string, s store.Settled, events []store.Released, at time.Time) error {
	if !s.Due() {
		return errors.New("released while not due")
	}
	f.released = append(f.released, events)
	f.at = append(f.at, at)
	return nil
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
