package main

import (
	"context"
	"log/slog"
	"math"
	"runtime"
	"runtime/debug"
	"time"

	"runsten/internal/collector"
)

// memoryEvery is the pace of the memory's line: a slow leak shows over hours; a sudden
// rise in the line of the vehicle whose pass made it (collector's heapGrew), or, when the
// pass is killed before its end, in this line's vehicle in progress.
const memoryEvery = time.Minute

// memoryLimitMiB is GOMEMLIMIT in MiB, 0 when it is not set.
func memoryLimitMiB() int64 {
	limit := debug.SetMemoryLimit(-1) // reads it
	if limit == math.MaxInt64 {
		return 0
	}
	return limit >> 20
}

// logMemory logs the heap, the memory obtained from the OS, the goroutines and the
// vehicle whose pass runs, if any, every memoryEvery until ctx is canceled.
func logMemory(ctx context.Context, log *slog.Logger, c *collector.Collector) {
	t := time.NewTicker(memoryEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			args := []any{
				"heap_mib", collector.HeapBytes() >> 20, "total_mib", collector.TotalBytes() >> 20,
				"goroutines", runtime.NumGoroutine(),
			}
			if account, vehicle, provider, ok := c.Passing(); ok {
				args = append(args, "passing_account", account, "passing_vehicle", vehicle, "passing_provider", provider)
			}
			log.Info("memory", args...)
		}
	}
}
