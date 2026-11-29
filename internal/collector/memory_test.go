package collector

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"runsten/internal/platform/clock"
)

func TestHeapGrowthLogged(t *testing.T) {
	t0 := time.Date(2026, 9, 28, 6, 0, 0, 0, time.UTC)
	iv := DefaultIntervals()
	for _, tc := range []struct {
		name   string
		growth uint64
		logged bool
	}{
		{"an ordinary pass", 4 << 20, false},
		{"a pass that takes the memory", 48 << 20, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			c := New(&scriptedAPI{}, &memStore{targets: []Target{target()}}, fixedToken{}, clock.NewManual(t0), iv,
				DefaultQuota(), slog.New(slog.NewTextHandler(&logs, nil)), nil, nil)
			heap := uint64(70 << 20)
			c.heap = func() uint64 { v := heap; heap += tc.growth; return v }
			if err := c.PollOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			line := strings.Contains(logs.String(), "vehicle pass grew the heap")
			if line != tc.logged {
				t.Fatalf("logged %v, want %v:\n%s", line, tc.logged, &logs)
			}
			// The target's provider is empty: Volvo's, named.
			if tc.logged && !strings.Contains(logs.String(), "vehicle="+target().VehicleID+" provider=volvo ") {
				t.Errorf("the vehicle or its provider is not named:\n%s", &logs)
			}
			if _, _, _, ok := c.Passing(); ok {
				t.Error("a pass is still told as running after PollOnce")
			}
		})
	}
}

func TestMemoryBytes(t *testing.T) {
	if HeapBytes() == 0 || TotalBytes() < HeapBytes() {
		t.Fatalf("the runtime's metrics are not read: heap %d, total %d", HeapBytes(), TotalBytes())
	}
}
