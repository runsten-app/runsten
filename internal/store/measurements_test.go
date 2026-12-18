package store

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"runsten/internal/api"
	"runsten/internal/core"
	"runsten/internal/oauth"
)

func TestChargingMeasurements(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "a", "WBA00000000000001")
	b, other := newVehicle(t, s, "b", "WBA00000000000002")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	place, err := s.CreatePlace(ctx, a, home(t))
	check(err)
	foreign, err := s.CreatePlace(ctx, b, home(t))
	check(err)
	m := core.ChargingMeasurement{
		MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "session-42"},
		Charger:        "wallbox", PlaceID: place, Start: t0, End: t0.Add(time.Hour), KWh: 20, ResolutionKWh: 0.01, Coverage: "complete", Method: "session",
	}
	put := func() { t.Helper(); check(s.PutMeasurement(ctx, a, m)) }
	put()
	put()
	bad := m
	bad.VehicleID = other
	if err := s.PutMeasurement(ctx, a, bad); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("foreign vehicle: %v", err)
	}
	bad = m
	bad.PlaceID = foreign
	if err := s.PutMeasurement(ctx, a, bad); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("foreign place: %v", err)
	}
	check(s.DeleteMeasurement(ctx, b, m.MeasurementKey))
	export := func(account string) bool {
		var buf bytes.Buffer
		check(s.ExportAccount(ctx, account, t0, nil, &buf))
		return bytes.Contains(buf.Bytes(), []byte("session-42"))
	}
	if !export(a) || export(b) {
		t.Fatal("export isolation")
	}
	read := func(vehicle string, q api.EventQuery) []core.Charge {
		t.Helper()
		p, err := s.ListCharges(ctx, a, vehicle, q)
		check(err)
		return p.Charges
	}
	if len(read(v, api.EventQuery{})) != 0 {
		t.Fatal("created a charge")
	}
	save := func(id string, cs []core.Charge) {
		t.Helper()
		check(s.SaveDerivation(ctx, a, id, time.Time{}, core.Result{Charges: cs}))
	}
	cs := chargesAt(0)
	save(v, cs)
	assert := func(c core.Charge, reason string, kwh float64) {
		t.Helper()
		got := c.Measurement
		if got.Reason != reason || (got.Selected != nil) != (kwh != 0) || got.Selected != nil && got.Selected.KWh != kwh {
			t.Fatalf("want %q %v, got %+v %+v", reason, kwh, got, got.Selected)
		}
	}
	first := func() core.Charge { return read(v, api.EventQuery{Limit: 1})[0] }
	assert(first(), "matched", 20)
	m.KWh = 22
	put()
	put()
	cs[0].DetectedAt = cs[0].DetectedAt.Add(time.Minute)
	save(v, cs)
	assert(first(), "matched", 22)
	// Two manufacturer records separated by a pause and one charger total.
	check(s.SaveChargeSessions(ctx, a, v, "bmw", []core.ChargeSession{
		{Start: t0, End: t0.Add(20 * time.Minute), EnergyGridKWh: some(10)},
		{Start: t0.Add(40 * time.Minute), End: m.End, EnergyGridKWh: some(11)},
	}, core.Value[core.Capacity]{}))
	c := first()
	if c.EnergyGridKWh != some(21) || (core.Pricing{}).ChargeEnergy(c).ChargerKWh.V != 22 {
		t.Fatalf("BMW and charger: %+v", c)
	}
	duplicate := m
	duplicate.Source = "evcc"
	check(s.PutMeasurement(ctx, a, duplicate))
	assert(first(), "duplicate", 22)
	duplicate.KWh = 24
	check(s.PutMeasurement(ctx, a, duplicate))
	assert(first(), "conflict", 0)
	if (core.Pricing{}).ChargeEnergy(first()).ChargerKWh.V != 21 {
		t.Fatal("lost manufacturer fallback")
	}
	check(s.DeleteMeasurement(ctx, a, duplicate.MeasurementKey))
	conn, err := s.SaveConnection(ctx, a, oauth.Credentials{AccessToken: "a"})
	check(err)
	second, err := s.AddVehicle(ctx, a, conn, "WBA00000000000003")
	check(err)
	save(second, cs)
	assert(first(), "ambiguous", 0)
	assert(read(second, api.EventQuery{})[0], "ambiguous", 0)
	m.VehicleID = v
	put()
	assert(first(), "matched", 22)
	assert(read(second, api.EventQuery{})[0], "", 0)
	m.Coverage = "partial"
	put()
	assert(first(), "incomplete", 0)
	m.Coverage = "complete"
	m.End = t0.Add(30 * time.Minute)
	put()
	assert(first(), "incomplete", 0)
	m.End = t0.Add(time.Hour)
	put()
	// A rebuild splits a charge. Neither a page nor a time filter can hide
	// the other half from the decision.
	split := chargesAt(0, 0)
	mid := t0.Add(30 * time.Minute)
	split[0].End = core.Bounds{After: mid, Before: mid}
	split[1].Start = core.Bounds{After: mid, Before: mid}
	split[1].DetectedAt = mid
	save(v, split)
	assert(first(), "ambiguous", 0)
	assert(read(v, api.EventQuery{To: mid})[0], "ambiguous", 0)
	ref := api.EventRef{DetectedAt: split[0].DetectedAt}
	detail, ok, err := s.FindCharge(ctx, a, v, ref)
	check(err)
	if !ok {
		t.Fatal("missing detail")
	}
	assert(detail.Charges[0], "ambiguous", 0)
	save(v, cs)
	assert(first(), "matched", 22)
	check(s.SetChargePlace(ctx, a, v, api.EventRef{DetectedAt: cs[0].DetectedAt}, core.Value[core.PlaceMark]{OK: true}))
	assert(first(), "", 0)
	check(s.DeleteMeasurement(ctx, a, m.MeasurementKey))
	check(s.DeleteMeasurement(ctx, a, m.MeasurementKey))
	if export(a) {
		t.Fatal("withdrawal")
	}
	put()
	check(s.DeleteVehicle(ctx, a, v))
	if export(a) {
		t.Fatal("vehicle deletion")
	}
	m.VehicleID = ""
	put()
	check(s.DeletePlace(ctx, a, place))
	if export(a) {
		t.Fatal("place deletion")
	}
}
