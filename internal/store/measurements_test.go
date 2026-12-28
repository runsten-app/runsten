package store

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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
	m.End = t0.Add(3 * time.Hour)
	m.Periods = []core.DeliveryPeriod{{Start: t0, End: t0.Add(time.Hour), KWh: 18}, {Start: t0.Add(2 * time.Hour), End: m.End, KWh: 2}}
	put()
	put()
	assert(first(), "matched", 18)
	if err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE charging_measurements SET id=gen_random_uuid(), kwh=19 WHERE place_id=$1", place)
		return err
	}); err == nil {
		t.Fatal("old writer retained stale periods")
	}
	rest, _, err := s.UnassignedMeasurements(ctx, a, time.Time{}, "")
	check(err)
	if len(rest) != 1 || rest[0].Reading.KWh != 2 || len(rest[0].Targets) != 0 {
		t.Fatalf("unassigned periods: %+v", rest)
	}
	m.Periods[0].KWh, m.Periods[1].KWh = 17, 3
	put()
	assert(first(), "matched", 17)
	save(v, chargesAt(0, 2))
	both := read(v, api.EventQuery{})
	if len(both) != 2 {
		t.Fatalf("expected two charges, got %d", len(both))
	}
	for _, c := range both {
		if c.Start.After.Equal(t0) {
			assert(c, "matched", 17)
		} else {
			assert(c, "matched", 3)
		}
	}
	rest, _, err = s.UnassignedMeasurements(ctx, a, time.Time{}, "")
	check(err)
	if len(rest) != 0 {
		t.Fatal("fully assigned session still listed")
	}
	save(v, cs)
	m.Periods = nil
	m.End = t0.Add(time.Hour)
	m.Supply = &core.Supply{Method: "reported", Intervals: []core.SupplyInterval{{Start: m.Start, End: m.End, Grid: 6, Solar: 14}}}
	put()
	for _, query := range []string{"UPDATE charging_measurements SET id=gen_random_uuid(), kwh=19 WHERE place_id=$1", "DELETE FROM place_tariffs WHERE place_id=$1"} {
		err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, query, place)
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "P0001" {
			t.Fatalf("legacy write %s: %v", query, err)
		}
	}
	if b := first().Measurement.Selected.SupplyBalance(); b.Solar != 14 || b.Grid != 6 {
		t.Fatal(b)
	}
	extraReading := m
	extraReading.ExternalKey = "another"
	extraReading.Charger = "other"
	extraReading.Coverage = "partial"
	check(s.PutMeasurement(ctx, a, extraReading))
	if b := first().Measurement.Selected.SupplyBalance(); b.Grid != 6 || b.Solar != 14 {
		t.Fatal(b)
	}
	check(s.DeleteMeasurement(ctx, a, extraReading.MeasurementKey))
	m.Supply = nil
	put()
	checkPricing := func(want float64) {
		t.Helper()
		ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
		detail, found, err := s.FindCharge(ctx, a, v, ref)
		check(err)
		period, err := s.PeriodEvents(ctx, a, v, t0, t0.Add(2*time.Hour))
		check(err)
		receipts, err := s.ReceiptMatchData(ctx, a, t0, t0.Add(2*time.Hour))
		check(err)
		if !found || len(period.Charges) != 1 || len(receipts.Candidates) != 1 {
			t.Fatal("missing pricing input")
		}
		for _, ch := range []core.Charge{first(), detail.Charges[0], period.Charges[0], receipts.Candidates[0].Charge} {
			energy, eta := (core.Pricing{}).GridEnergy(ch)
			if energy != some(want) || eta.OK {
				t.Fatalf("billed %v, efficiency %v, want %v", energy, eta, want)
			}
		}
	}
	checkPricing(20)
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
	checkPricing(22)
	duplicate := m
	duplicate.Source = "evcc"
	check(s.PutMeasurement(ctx, a, duplicate))
	assert(first(), "duplicate", 22)
	duplicate.KWh = 24
	check(s.PutMeasurement(ctx, a, duplicate))
	assert(first(), "conflict", 0)
	checkPricing(21)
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
	unused, _, err := s.UnassignedMeasurements(ctx, a, time.Time{}, "")
	check(err)
	if len(unused) != 1 || len(unused[0].Targets) != 2 || unused[0].Targets[0].Vehicle == unused[0].Targets[1].Vehicle {
		t.Fatalf("cross-vehicle targets: %+v", unused)
	}
	m.VehicleID = v
	m.Supply = &core.Supply{Method: "reported", Intervals: []core.SupplyInterval{{Start: m.Start, End: m.End, Grid: 6, Solar: 16}}}
	put()
	if b := first().Measurement.Selected.SupplyBalance(); b.Unknown != 22 {
		t.Fatal(b)
	}
	m.Supply = nil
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

// A missing privilege aborts a PostgreSQL statement. The savepoint must
// preserve the charge and the user's edit, with the prior pricing fallback.
func TestMeasurementFailure(t *testing.T) {
	s, url := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "a", "WBA00000000000001")
	place, err := s.CreatePlace(ctx, a, home(t))
	if err != nil {
		t.Fatal(err)
	}
	cs := chargesAt(0)
	if err := s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: cs}); err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if _, err := db.Exec(ctx, "REVOKE SELECT ON charging_measurements FROM runsten_app"); err != nil {
		t.Fatal(err)
	}
	ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
	mark := core.Value[core.PlaceMark]{OK: true, V: core.PlaceMark{PlaceID: core.Value[string]{V: place, OK: true}}}
	if err := s.SetChargePlace(ctx, a, v, ref, mark); err != nil {
		t.Fatal(err)
	}
	cost := core.EnteredCost{ChargeDetectedAt: ref.DetectedAt, AmountMinor: 1240}
	if err := s.SetChargeCost(ctx, a, v, cost); err != nil {
		t.Fatal(err)
	}
	p, found, err := s.FindCharge(ctx, a, v, ref)
	if err != nil || !found || p.Charges[0].PlaceMark != mark || p.Charges[0].Measurement.Reason != "unavailable" {
		t.Fatalf("detail after edit: %+v %v", p, err)
	}
	if len(p.Entered) != 1 || p.Entered[0].AmountMinor != cost.AmountMinor {
		t.Fatalf("missing saved cost: %+v", p.Entered)
	}
	p, err = s.ListCharges(ctx, a, v, api.EventQuery{})
	if err != nil || len(p.Charges) != 1 || p.Charges[0].Measurement.Reason != "unavailable" {
		t.Fatalf("list: %+v %v", p, err)
	}
	period, err := s.PeriodEvents(ctx, a, v, t0, t0.Add(2*time.Hour))
	if err != nil || len(period.Charges) != 1 || period.Charges[0].Measurement.Reason != "unavailable" {
		t.Fatalf("period: %+v %v", period, err)
	}
}

func TestDriverMeasurements(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	b, w := newVehicle(t, s, "other", "WBA00000000000002")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cs := chargesAt(0)
	save := func() { t.Helper(); check(s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: cs})) }
	save()
	check(s.SaveDerivation(ctx, b, w, time.Time{}, core.Result{Charges: cs}))
	ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
	edit := api.MeasurementEdit{Start: t0, End: t0.Add(time.Hour), Action: "save", KWh: new(23.5), Resolution: new(0.1)}
	apply := func() { t.Helper(); check(s.EditMeasurement(ctx, a, v, ref, edit)) }
	read := func(reason string) core.MeasurementMatch {
		t.Helper()
		p, ok, err := s.FindCharge(ctx, a, v, ref)
		check(err)
		if !ok || p.Charges[0].Measurement.Reason != reason {
			t.Fatalf("expected %s, got %+v", reason, p.Charges)
		}
		e := (core.Pricing{}).ChargeEnergy(p.Charges[0])
		if e.BatteryKWh.OK || e.LossesKWh.OK {
			t.Fatal("invented battery or losses")
		}
		return e.Measurement
	}
	list := func(account string, want int) {
		t.Helper()
		ms, next, err := s.UnassignedMeasurements(ctx, account, time.Time{}, "")
		check(err)
		if len(ms) != want || next != "" {
			t.Fatalf("unassigned: %+v", ms)
		}
	}
	check(s.SetChargeCost(ctx, a, v, core.EnteredCost{ChargeDetectedAt: ref.DetectedAt, AmountMinor: 1250}))
	apply()
	id := read("matched").Selected.ID
	edit.KWh = new(24.5)
	apply()
	for _, action := range []string{"choose", "remove"} {
		stale := edit
		stale.Action, stale.ID = action, id
		if err := s.EditMeasurement(ctx, a, v, ref, stale); !errors.Is(err, api.ErrNotFound) {
			t.Fatalf("stale %s: %v", action, err)
		}
	}
	id = read("matched").Selected.ID
	apply()
	if got := read("matched").Selected; got.KWh != 24.5 || got.ID != id {
		t.Fatal(got)
	}
	list(a, 0)
	edit.Action, edit.ID = "choose", id
	apply()
	cs[0].DetectedAt = cs[0].DetectedAt.Add(time.Minute)
	ref.DetectedAt = cs[0].DetectedAt
	save()
	read("chosen")
	cs[0].End.Before = cs[0].End.Before.Add(time.Minute)
	save()
	if got := read("confirmation"); got.Selected != nil || !got.Options[0].Confirm {
		t.Fatal("uncertain link")
	}
	list(a, 1)
	list(b, 0)
	edit.End = cs[0].End.Before
	if err := s.EditMeasurement(ctx, a, v, ref, edit); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("confirmed implicitly: %v", err)
	}
	edit.Action = "confirm"
	apply()
	read("chosen")
	edit.Action = "undo"
	apply()
	read("matched")
	place, err := s.CreatePlace(ctx, a, home(t))
	check(err)
	read("confirmation")
	if err := s.EditMeasurement(ctx, a, v, ref, edit); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("stale place: %v", err)
	}
	edit.Place, edit.Action = place, "confirm"
	apply()
	read("chosen")
	edit.Action = "remove"
	foreign := edit
	foreign.Place, foreign.End = "", t0.Add(time.Hour)
	if err := s.EditMeasurement(ctx, b, w, api.EventRef{DetectedAt: chargesAt(0)[0].DetectedAt}, foreign); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("foreign removal: %v", err)
	}
	apply()
	read("")
	p, _, err := s.FindCharge(ctx, a, v, ref)
	check(err)
	if len(p.Entered) != 1 || p.Entered[0].AmountMinor != 1250 {
		t.Fatal("lost entered cost")
	}
}

func TestChooseCompetingMeasurements(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	place, err := s.CreatePlace(ctx, a, home(t))
	check(err)
	m := core.ChargingMeasurement{MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "42"}, PlaceID: place, Start: t0, End: t0.Add(time.Hour), Coverage: "complete", Method: "session", ResolutionKWh: 0.1, KWh: 22}
	check(s.PutMeasurement(ctx, a, m))
	m.Source = "evcc"
	m.KWh = 24
	check(s.PutMeasurement(ctx, a, m))
	list := func(want int) {
		t.Helper()
		ms, _, err := s.UnassignedMeasurements(ctx, a, time.Time{}, "")
		check(err)
		if len(ms) != want {
			t.Fatalf("unassigned: %+v", ms)
		}
	}
	list(2)
	paths, err := s.MeasurementSources(ctx, a, time.Time{})
	check(err)
	if len(paths) != 2 || paths[0].Received == nil || paths[0].Via != "evcc" || paths[1].Via != "Home Assistant" || paths[0].Number != paths[1].Number {
		t.Fatalf("paths: %+v", paths)
	}
	check(s.PutMeasurement(ctx, a, m))
	again, err := s.MeasurementSources(ctx, a, time.Time{})
	check(err)
	if !again[0].Received.Equal(*paths[0].Received) {
		t.Fatal("retry changed receipt time")
	}
	hidden, err := s.MeasurementSources(ctx, a, m.End)
	check(err)
	if len(hidden) != 0 {
		t.Fatal(hidden)
	}
	cs := chargesAt(0)
	check(s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: cs}))
	ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
	read := func() core.MeasurementMatch {
		t.Helper()
		p, _, err := s.FindCharge(ctx, a, v, ref)
		check(err)
		return p.Charges[0].Measurement
	}
	got := read()
	if got.Selected != nil || got.Reason != "conflict" || len(got.Options) != 2 {
		t.Fatal(got)
	}
	unused, _, err := s.UnassignedMeasurements(ctx, a, t0.Add(30*time.Minute), "")
	check(err)
	if len(unused) != 2 || len(unused[0].Targets) != 1 || unused[0].Targets[0].Vehicle != v {
		t.Fatal(unused)
	}
	edit := api.MeasurementEdit{Action: "choose", Place: place, Start: t0, End: m.End}
	for _, o := range got.Options {
		edit.ID = o.Reading.ID
		check(s.EditMeasurement(ctx, a, v, ref, edit))
		if got := read(); got.Reason != "chosen" || got.Selected.KWh != o.Reading.KWh {
			t.Fatal(got)
		}
		list(1)
	}
	edit.Action = "undo"
	check(s.EditMeasurement(ctx, a, v, ref, edit))
	if read().Reason != "conflict" {
		t.Fatal("choice not cleared")
	}
	list(2)
	m.Coverage = "partial"
	check(s.PutMeasurement(ctx, a, m))
	edit.Action = "choose"
	edit.ID = read().Options[0].Reading.ID
	if err := s.EditMeasurement(ctx, a, v, ref, edit); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("partial: %v", err)
	}
}

func TestMeasurementReview(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	place, err := s.CreatePlace(ctx, a, home(t))
	check(err)
	m := core.ChargingMeasurement{MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "42"}, PlaceID: place, Start: t0, End: t0.Add(time.Hour), Coverage: "complete", Method: "session", ResolutionKWh: 0.1, KWh: 22}
	check(s.PutMeasurement(ctx, a, m))
	cs := chargesAt(0)
	check(s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: cs}))
	ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
	read := func() core.MeasurementMatch {
		t.Helper()
		p, _, err := s.FindCharge(ctx, a, v, ref)
		check(err)
		return p.Charges[0].Measurement
	}
	edit := api.MeasurementEdit{Action: "choose", Place: place, Start: t0, End: m.End, ID: read().Selected.ID}
	apply := func() { t.Helper(); check(s.EditMeasurement(ctx, a, v, ref, edit)) }
	apply()
	check(s.PutMeasurement(ctx, a, m))
	if got := read(); got.Reason != "chosen" || got.Selected.ID != edit.ID {
		t.Fatalf("retry: %+v", got)
	}
	m.KWh = 25
	check(s.PutMeasurement(ctx, a, m))
	if err := s.EditMeasurement(ctx, a, v, ref, edit); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("stale candidate: %v", err)
	}
	got := read()
	if got.Selected != nil || got.Reason != "confirmation" || len(got.Options) != 1 || got.Options[0].Reading.ID == edit.ID {
		t.Fatalf("correction: %+v", got)
	}
	edit.Action, edit.ID = "confirm", got.Options[0].Reading.ID
	apply()
	if got := read(); got.Selected.KWh != 25 || got.Reason != "chosen" {
		t.Fatal(got)
	}
	check(s.SetChargePlace(ctx, a, v, ref, core.Value[core.PlaceMark]{OK: true}))
	edit.Place = ""
	if got := read(); got.Reason != "confirmation" || !got.Options[0].Chosen || !got.Options[0].Confirm {
		t.Fatalf("place change: %+v", got)
	}
	apply()
	if read().Reason != "chosen" {
		t.Fatal("confirmation failed")
	}
	edit.Action = "undo"
	apply()
	if got := read(); len(got.Options) != 0 || got.Selected != nil {
		t.Fatal("automatic place restriction lost")
	}
}

func TestIdenticalImportedMeasurementWindows(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	place, err := s.CreatePlace(ctx, a, home(t))
	check(err)
	end := t0.Add(time.Hour)
	insert := func(id string) {
		check(s.inAccount(ctx, a, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO imported_charges(account_id,vehicle_id,source,source_id,started_at,ended_at) VALUES($1,$2,'test',$3,$4,$5)`, a, v, id, t0, end)
			return err //nolint:wrapcheck // wrapped by inAccount
		}))
	}
	insert("one")
	ref := api.EventRef{Source: "test", SourceID: "one"}
	edit := api.MeasurementEdit{Action: "save", Start: t0, End: end, Place: place, KWh: new(21.), Resolution: new(1.)}
	check(s.EditMeasurement(ctx, a, v, ref, edit))
	p, _, err := s.FindCharge(ctx, a, v, ref)
	check(err)
	edit.ID = p.Charges[0].Measurement.Selected.ID
	insert("two")
	check(s.PutMeasurement(ctx, a, core.ChargingMeasurement{
		MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "42"},
		PlaceID:        place, Start: t0, End: end, Coverage: "complete", Method: "session", ResolutionKWh: 0.1, KWh: 22,
	}))
	unused, _, err := s.UnassignedMeasurements(ctx, a, time.Time{}, "")
	check(err)
	if len(unused) != 2 || len(unused[0].Targets) != 0 || len(unused[1].Targets) != 0 {
		t.Fatalf("identical imports: %+v", unused)
	}
	for _, action := range []string{"save", "choose", "confirm"} {
		edit.Action = action
		if err := s.EditMeasurement(ctx, a, v, ref, edit); !errors.Is(err, api.ErrNotFound) {
			t.Fatalf("%s: %v", action, err)
		}
	}
}

func TestMeasurementEditLocksChargeAgainstRebuild(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	cs := chargesAt(0)
	if err := s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: cs}); err != nil {
		t.Fatal(err)
	}
	ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
	err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		if err := lockMeasurementCharge(ctx, tx, v, ref); err != nil {
			return err
		}
		conflict := s.inAccount(ctx, a, func(other pgx.Tx) error {
			_, err := other.Exec(ctx, `SELECT 1 FROM charges WHERE vehicle_id=$1 AND detected_at=$2 FOR UPDATE NOWAIT`, v, ref.DetectedAt)
			return err //nolint:wrapcheck // wrapped by inAccount
		})
		var pg *pgconn.PgError
		if !errors.As(conflict, &pg) || pg.Code != "55P03" {
			t.Errorf("expected row lock conflict, got %v", conflict)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCorrectedDeliveryChoice(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	account, v := newVehicle(t, s, "driver", "WBA00000000000001")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	place, err := s.CreatePlace(ctx, account, home(t))
	check(err)
	cs := chargesAt(0, 2)
	check(s.SaveDerivation(ctx, account, v, time.Time{}, core.Result{Charges: cs}))
	m := core.ChargingMeasurement{MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "42"}, Charger: "garage", PlaceID: place, Start: t0, End: t0.Add(3 * time.Hour), Coverage: "complete", Method: "session", ResolutionKWh: 0.1, KWh: 22}
	put := func(i int) {
		m.Periods = []core.DeliveryPeriod{{Start: cs[i].Start.After, End: cs[i].End.Before, KWh: 22}}
		check(s.PutMeasurement(ctx, account, m))
	}
	read := func(i int) core.MeasurementMatch {
		p, _, err := s.FindCharge(ctx, account, v, api.EventRef{DetectedAt: cs[i].DetectedAt})
		check(err)
		return p.Charges[0].Measurement
	}
	put(0)
	ref := api.EventRef{DetectedAt: cs[0].DetectedAt}
	edit := api.MeasurementEdit{Action: "choose", Place: place, Start: t0, End: cs[0].End.Before, ID: read(0).Selected.ID}
	check(s.EditMeasurement(ctx, account, v, ref, edit))
	put(1)
	got := read(0)
	if got.Reason != "confirmation" || got.Selected != nil || len(got.Options) != 1 || got.Options[0].Selectable || !got.Options[0].Chosen {
		t.Fatal(got)
	}
	edit.Action, edit.ID = "undo", got.Options[0].Reading.ID
	check(s.EditMeasurement(ctx, account, v, ref, edit))
	if len(read(0).Options) != 0 || read(1).Reason != "matched" {
		t.Fatal("undo did not release corrected periods")
	}

	// Simulate the previous API with the same account role and no period flags.
	for _, q := range []string{
		"SELECT kwh FROM charging_measurements",
		`INSERT INTO charging_measurements AS old (account_id,source,instance,external_key,charger,place_id,started_at,ended_at,kwh,resolution_kwh,coverage,method)
 VALUES ($1,'ha','garage','42','garage',$2,$3,$4,22,0.1,'complete','session')
 ON CONFLICT (account_id,source,instance,external_key) DO UPDATE SET id=excluded.id WHERE old.kwh<>excluded.kwh`,
	} {
		err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL runsten.period_read='off'"); err != nil {
				return err
			}
			var args []any
			if q[0] == 'I' {
				args = []any{account, place, m.Start, m.End}
			}
			_, err := tx.Exec(ctx, q, args...)
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "P0001" {
			t.Fatalf("legacy access %s: %v", q, err)
		}
	}
	m.Periods = nil
	check(s.PutMeasurement(ctx, account, m))
	if read(1).Selected != nil {
		t.Fatal("replacement kept old periods")
	}
}

func TestMeasurementSourcePeriod(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := newVehicle(t, s, "driver", "WBA00000000000001")
	place, err := s.CreatePlace(ctx, a, home(t))
	if err != nil {
		t.Fatal(err)
	}
	put := func(m core.ChargingMeasurement) {
		t.Helper()
		if err := s.PutMeasurement(ctx, a, m); err != nil {
			t.Fatal(err)
		}
	}
	latest := core.ChargingMeasurement{
		MeasurementKey: core.MeasurementKey{Source: "ha", Instance: "garage", ExternalKey: "2"},
		PlaceID:        place, Start: t0, End: t0.Add(time.Hour), Coverage: "complete", Method: "session", ResolutionKWh: 0.1, KWh: 22,
	}
	early := latest
	early.ExternalKey, early.Coverage = "1", "partial"
	early.Start, early.End = t0.Add(-3*time.Hour), t0.Add(-2*time.Hour)
	put(early)
	put(latest)
	check := func(from, first time.Time) time.Time {
		t.Helper()
		paths, err := s.MeasurementSources(ctx, a, from)
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) != 1 || !paths[0].FirstObservedAt.Equal(first) || !paths[0].End.Equal(latest.End) ||
			paths[0].Coverage != latest.Coverage || paths[0].Received == nil {
			t.Fatalf("want first observation %v and latest session details, got %+v", first, paths)
		}
		return *paths[0].Received
	}
	before := check(time.Time{}, early.Start)
	early.Start = early.Start.Add(15 * time.Minute)
	put(early)
	if !check(time.Time{}, early.Start).After(before) {
		t.Fatal("late correction did not advance receipt time")
	}
	cutoff := early.Start.Add(time.Minute)
	check(cutoff, cutoff)
	check(early.End, latest.Start)
}
