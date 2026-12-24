package api

import (
	"context"
	"math"
	"net/http"
	"reflect"
	"testing"

	"runsten/internal/core"
)

func (m *memReader) SetCapacityWhenNew(_ context.Context, acc, vehicle string, kwh *float64) error {
	m.writes++
	if m.modelErr != nil {
		return m.modelErr
	}
	for i, v := range m.vehicles[acc] {
		if v.ID == vehicle {
			m.vehicles[acc][i].CapacityWhenNewKWh = kwh
			return nil
		}
	}
	return ErrNotFound
}

func TestCapacityWhenNew(t *testing.T) {
	e, c := readerEnv(t)
	charges, trips, entered := batteryHistory()
	e.reader.charges[car], e.reader.trips[car] = charges, trips
	e.reader.entered = append(e.reader.entered, entered...)
	base := e.api.URL + "/api/v1/vehicles/"
	put := func(id, value string, status int) {
		t.Helper()
		r, body := do(t, noFollow(), http.MethodPut, base+id+"/capacity-when-new", jsonType, `{"capacity_when_new_kwh":`+value+`}`, c)
		if r.status != status {
			t.Fatalf("%s: %d %s", value, r.status, body)
		}
	}
	read := func(id string) batteryView { return readBattery(t, base+id+"/battery?owner_reference=true", c) }
	put(foreign, "80", http.StatusNotFound)
	if r, _ := do(t, noFollow(), http.MethodPut, base+car+"/capacity-when-new", "text/plain", `{"capacity_when_new_kwh":null}`, c); r.status != http.StatusUnsupportedMediaType {
		t.Errorf("plain text: %d", r.status)
	}
	snapshot := &e.reader.current[car][0].Snapshot
	snapshot.Covers |= core.FieldStateOfHealth
	snapshot.StateOfHealthPct = core.Some(96.5, h(5, 0))
	before := read(car)
	if before.VendorHealth == nil || before.Cycles == nil || before.Reference == nil || before.Current == nil {
		t.Fatal("expected health, cycles, reference and current estimate before comparison")
	}
	// Far enough from the median to reject estimates if used as a filter.
	put(car, "120.5", http.StatusOK)
	if legacy := readBattery(t, base+car+"/battery", c); !reflect.DeepEqual(before, legacy) {
		t.Error("a client without owner_reference received a different comparison")
	}
	after := read(car)
	want := int(math.Round((before.Current.CapacityKWh/120.5 - 1) * 100))
	if after.Reference == nil || after.Reference.Source != "owner" || after.Reference.CapacityKWh != 120.5 ||
		after.DeviationPct == nil || *after.DeviationPct != want {
		t.Fatalf("comparison: %+v", after)
	}
	after.Reference, after.DeviationPct = before.Reference, before.DeviationPct
	if !reflect.DeepEqual(before, after) {
		t.Error("setting changed battery history")
	}
	if read(parked).Reference != nil {
		t.Error("another vehicle inherited setting")
	}
	for _, bad := range []string{"0", "-1", `"75"`} {
		put(car, bad, http.StatusBadRequest)
	}
	put(car, "null", http.StatusOK)
	if !reflect.DeepEqual(before, read(car)) {
		t.Error("reset did not restore automatic comparison")
	}
	put(parked, "80", http.StatusOK)
	if b := read(parked); b.Reference == nil || b.DeviationPct != nil || b.Cycles != nil {
		t.Error("no current estimate")
	}
	e.reader.charges[parked] = charges
	if b := read(parked); b.DeviationPct == nil || b.Cycles != nil {
		t.Error("comparison without automatic reference")
	}
}

func TestCapacityWhenNewReadFailure(t *testing.T) {
	e, c := readerEnv(t)
	e.server.States = failingStates{}
	writes := e.reader.writes
	for _, value := range []string{"75", "null"} {
		r, _ := do(t, noFollow(), http.MethodPut, e.api.URL+"/api/v1/vehicles/"+car+"/capacity-when-new", jsonType, `{"capacity_when_new_kwh":`+value+`}`, c)
		if r.status != http.StatusInternalServerError || e.reader.writes != writes {
			t.Fatalf("status %d, writes %d", r.status, e.reader.writes-writes)
		}
	}
}
