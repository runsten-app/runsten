package collector

import "runtime/metrics"

// heapGrowthLogged is the growth of the heap over one vehicle's pass that is logged:
// far above what a pass allocates, so that the line names the vehicle, and its
// provider, when one response or one derivation takes the memory a container's limit
// would kill the collector for, without a line of its own.
const heapGrowthLogged = 32 << 20

// heapObjects is the runtime's metric of the heap's objects, live or not yet swept.
const heapObjects = "/memory/classes/heap/objects:bytes"

// HeapBytes returns the bytes of the heap's objects, live or not yet swept. It reads
// runtime/metrics, which does not stop the world as runtime.ReadMemStats does.
func HeapBytes() uint64 {
	s := []metrics.Sample{{Name: heapObjects}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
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
		"provider", t.Provider, "heap_before_mib", before>>20, "heap_after_mib", after>>20)
}
