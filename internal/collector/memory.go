package collector

import "runtime/metrics"

// heapGrowthLogged is the growth of the heap over one vehicle's pass that is logged:
// far above what a pass allocates, so that the line names the vehicle, and its
// provider, when one response or one derivation takes the memory a container's limit
// would kill the collector for, without a line of its own.
const heapGrowthLogged = 32 << 20

// The runtime's metrics read: the heap's objects, live or not yet swept, and all the
// memory the runtime obtained from the OS.
const (
	heapObjects = "/memory/classes/heap/objects:bytes"
	totalMemory = "/memory/classes/total:bytes"
)

// readBytes returns the runtime metric name, 0 if this runtime lacks it. It reads
// runtime/metrics, which does not stop the world as runtime.ReadMemStats does.
func readBytes(name string) uint64 {
	s := []metrics.Sample{{Name: name}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}

// HeapBytes returns the bytes of the heap's objects, live or not yet swept.
func HeapBytes() uint64 { return readBytes(heapObjects) }

// TotalBytes returns the bytes the runtime obtained from the OS, what a container's
// memory limit counts, short of what the binary maps.
func TotalBytes() uint64 { return readBytes(totalMemory) }

// Passing returns the vehicle whose pass runs now, if any: a periodic line names it, so
// that a pass killed before its end (heapGrew never runs) is still named.
func (c *Collector) Passing() (account, vehicle, provider string, ok bool) {
	t := c.passing.Load()
	if t == nil {
		return "", "", "", false
	}
	return t.AccountID, t.VehicleID, t.provider(), true
}

// heapGrew logs the vehicle whose pass grew the heap by heapGrowthLogged or more since
// before. Other goroutines (the streams, the publisher) allocate meanwhile: a line is a
// lead, not a proof.
func (c *Collector) heapGrew(t Target, before uint64) {
	after := c.heap()
	if after < before || after-before < heapGrowthLogged {
		return
	}
	c.log.Warn("vehicle pass grew the heap", "account", t.AccountID, "vehicle", t.VehicleID,
		"provider", t.provider(), "heap_before_mib", before>>20, "heap_after_mib", after>>20)
}
