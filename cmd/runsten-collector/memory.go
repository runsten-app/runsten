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

// memoryEvery is the pace of the memory's line: a slow leak shows over hours, a sudden
// rise in the line of the vehicle whose pass made it (collector's heapGrew).
const memoryEvery = 5 * time.Minute

// memoryLimitMiB is GOMEMLIMIT in MiB, 0 when it is not set.
func memoryLimitMiB() int64 {
	limit := debug.SetMemoryLimit(-1) // reads it
	if limit == math.MaxInt64 {
		return 0
	}
	return limit >> 20
}

// logMemory logs the heap and the goroutines every memoryEvery until ctx is canceled.
func logMemory(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(memoryEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			log.Info("memory", "heap_mib", collector.HeapBytes()>>20, "goroutines", runtime.NumGoroutine())
		}
	}
}
