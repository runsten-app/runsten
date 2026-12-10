package derive

import (
	"context"
	"errors"
	"testing"
	"time"

	"runsten/internal/core"
	"runsten/internal/tesla"
	"runsten/internal/volvo"
)

// scriptedStore fails where told to, and serves fixed snapshots.
type scriptedStore struct {
	cursorErr, snapErr, saveErr, sessionsErr error
	snaps                                    []Snapshot
	saved                                    *core.Result
}

func (s *scriptedStore) DerivationCursor(context.Context, string, string) (core.Cursor, error) {
	return core.Cursor{}, s.cursorErr
}

func (s *scriptedStore) SnapshotsSince(context.Context, string, string, time.Time, []core.Kind) ([]Snapshot, error) {
	return s.snaps, s.snapErr
}

func (s *scriptedStore) SnapshotsBetween(context.Context, string, string, time.Time, time.Time, []core.Kind, int) ([]Snapshot, error) {
	return s.snaps, s.snapErr
}

func (s *scriptedStore) SnapshotsWithin(context.Context, string, string, []core.Kind, []core.Interval, time.Duration, int) ([]Snapshot, error) {
	return s.snaps, s.snapErr
}

func (s *scriptedStore) SnapshotsIn(_ context.Context, _, _ string, _ []core.Kind, intervals []core.Interval) ([][]Snapshot, error) {
	out := make([][]Snapshot, len(intervals))
	for i := range out {
		out[i] = s.snaps
	}
	return out, s.snapErr
}

func (s *scriptedStore) SaveDerivation(_ context.Context, _, _ string, _ time.Time, res core.Result) error {
	s.saved = &res
	return s.saveErr
}

func (s *scriptedStore) SaveChargeSessions(context.Context, string, string, string, []core.ChargeSession, core.Value[core.Capacity]) error {
	return s.sessionsErr
}

func TestStoreErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	for name, st := range map[string]*scriptedStore{
		"cursor":    {cursorErr: boom},
		"snapshots": {snapErr: boom},
		"save":      {saveErr: boom},
	} {
		t.Run(name, func(t *testing.T) {
			d := New(st, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
			if err := d.Update(context.Background(), "a", "v"); !errors.Is(err, boom) {
				t.Errorf("err = %v", err)
			}
			if _, err := d.InProgress(context.Background(), "a", "v", nil); name != "save" && !errors.Is(err, boom) {
				t.Errorf("in progress: err = %v", err)
			}
		})
	}
}

func TestReadingsErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	at := time.Date(2026, 9, 28, 6, 0, 0, 0, time.UTC)
	d := New(&scriptedStore{snapErr: boom}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
	if _, err := d.Readings(context.Background(), "a", "v", at, at.Add(time.Hour), 10); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	// An unreadable response is skipped, as the derivation skips it.
	d = New(&scriptedStore{snaps: []Snapshot{{Kind: kind(volvo.EnergyState), FetchedAt: at, CheckedAt: at, Payload: []byte("{")}}}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
	if got, err := d.Readings(context.Background(), "a", "v", at, at.Add(time.Hour), 10); err != nil || len(got) != 0 {
		t.Errorf("readings = %+v, %v", got, err)
	}
}

// A source that does not tell whether its vehicle sleeps reads nothing; another reads the
// responses that tell it.
func TestSleepReadings(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	at := time.Date(2026, 9, 28, 6, 0, 0, 0, time.UTC)
	state := core.Kind{Source: tesla.Source, Endpoint: string(tesla.VehicleState)}
	st := &scriptedStore{snaps: []Snapshot{{Kind: state, FetchedAt: at, CheckedAt: at.Add(time.Hour), Payload: []byte(`{"response":{"state":"asleep"}}`)}}}
	if got, err := New(st, volvo.Normalizer{}, core.DefaultParams(), nil, quiet).SleepReadings(context.Background(), "a", "v", at, at.Add(time.Hour), 10); err != nil || got != nil {
		t.Errorf("volvo: %+v, %v", got, err)
	}
	d := New(st, Sources(volvo.Normalizer{}, tesla.Normalizer{}), core.DefaultParams(), nil, quiet)
	got, err := d.SleepReadings(context.Background(), "a", "v", at, at.Add(time.Hour), 10)
	if err != nil || len(got) != 1 || got[0].Snapshot.Sleep.V != core.Asleep || !got[0].CheckedAt.Equal(at.Add(time.Hour)) {
		t.Errorf("tesla: %+v, %v", got, err)
	}
	d = New(&scriptedStore{snapErr: boom}, tesla.Normalizer{}, core.DefaultParams(), nil, quiet)
	if _, err := d.SleepReadings(context.Background(), "a", "v", at, at.Add(time.Hour), 10); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

type failingCapacities struct{ err error }

func (f failingCapacities) NetCapacity(context.Context, string, string) (core.NetCapacity, error) {
	return nil, f.err
}

func TestCapacitiesError(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	st := &scriptedStore{}
	if err := New(st, volvo.Normalizer{}, core.DefaultParams(), failingCapacities{boom}, quiet).Update(context.Background(), "a", "v"); !errors.Is(err, boom) || st.saved != nil {
		t.Errorf("err = %v, saved %+v", err, st.saved)
	}
}

func TestUnreadableSnapshotSkipped(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 9, 28, 6, 0, 0, 0, time.UTC)
	st := &scriptedStore{snaps: []Snapshot{
		{Kind: kind(volvo.Odometer), FetchedAt: at, CheckedAt: at, Payload: []byte("{")},
		{
			Kind: kind(volvo.Odometer), FetchedAt: at.Add(time.Hour), CheckedAt: at.Add(time.Hour),
			Payload: []byte(`{"data":{"odometer":{"timestamp":"x","unit":"km","value":1}}}`),
		},
	}}
	res, err := New(st, volvo.Normalizer{}, core.DefaultParams(), nil, quiet).Rebuild(context.Background(), "a", "v")
	if err != nil || st.saved == nil || len(res.Trips) != 0 {
		t.Errorf("rebuild: %+v, %v", res, err)
	}
}

func kind(ep volvo.Endpoint) core.Kind { return core.Kind{Source: volvo.Source, Endpoint: string(ep)} }

func TestHealthErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	at := time.Date(2026, 9, 28, 6, 0, 0, 0, time.UTC)
	d := New(&scriptedStore{snapErr: boom}, volvo.Normalizer{}, core.DefaultParams(), nil, quiet)
	if _, err := d.Health(context.Background(), "a", "v", at); !errors.Is(err, boom) {
		t.Errorf("health: %v", err)
	}
	if _, err := d.HealthReadings(context.Background(), "a", "v", at, at.Add(time.Hour), 10); !errors.Is(err, boom) {
		t.Errorf("readings: %v", err)
	}
	// An unreadable response is skipped; one of a source no normalizer knows too.
	d = New(&scriptedStore{snaps: []Snapshot{
		{Kind: kind(volvo.Tyres), FetchedAt: at, CheckedAt: at, Payload: []byte("{")},
		{Kind: core.Kind{Source: "other", Endpoint: "tyres"}, FetchedAt: at, CheckedAt: at, Payload: []byte("{}")},
	}}, Sources(volvo.Normalizer{}), core.DefaultParams(), nil, quiet)
	if got, err := d.HealthReadings(context.Background(), "a", "v", at, at.Add(time.Hour), 10); err != nil || len(got) != 0 {
		t.Errorf("readings = %+v, %v", got, err)
	}
}
