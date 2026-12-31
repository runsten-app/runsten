package store

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/collector"
	"runsten/internal/core"
	"runsten/internal/volvo"
)

// refuelsAt are refuels filled within 5 minutes from each hour, and detected an hour on.
func refuelsAt(hs ...float64) []core.Refuel {
	var out []core.Refuel
	for _, h := range hs {
		out = append(out, core.Refuel{
			DetectedAt: hours(h + 1), Filled: core.Bounds{After: hours(h), Before: hours(h).Add(5 * time.Minute)},
			Sources: fromVolvo, LevelBeforeL: 14, LevelAfterL: 65.6,
		})
	}
	return out
}

func TestRefuels(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, v := newVehicle(t, s, "token", "YV1AAAAAAAAAAAAA1")
	refuels := refuelsAt(0, 100)
	refuels[1].BurnedL, refuels[1].OdometerKm = some(5.19), some(1080)
	refuels[1].Position = core.Value[core.Position]{V: core.Position{Lat: 45.7797, Lon: 4.927}, OK: true}
	save := func(t *testing.T, after time.Time, rs ...core.Refuel) {
		t.Helper()
		if err := s.SaveDerivation(ctx, a, v, after, core.Result{Refuels: rs}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T) api.RefuelHistory {
		t.Helper()
		h, err := s.Refuels(ctx, a, v)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	save(t, time.Time{}, refuels...)
	if h := read(t); !reflect.DeepEqual(h.Refuels, refuels) || len(h.Costs) != 2 || h.Currency.OK {
		t.Errorf("read %+v\nwant %+v", h, refuels)
	}
	// Replaced after the cursor only.
	save(t, hours(50), refuels[1])
	if h := read(t); !reflect.DeepEqual(h.Refuels, refuels) {
		t.Errorf("after an incremental derivation: %+v", h.Refuels)
	}
	noSource := refuelsAt(200)[0]
	noSource.Sources = nil
	if err := s.SaveDerivation(ctx, a, v, hours(150), core.Result{Refuels: []core.Refuel{noSource}}); err == nil {
		t.Error("a refuel without a source stored")
	}

	t.Run("entered, replaced, refused", func(t *testing.T) {
		first := core.RefuelCost{RefuelDetectedAt: refuels[1].DetectedAt, AmountMinor: 98750, Litres: some(56.12), Note: "OK"}
		for _, e := range []core.RefuelCost{first, {RefuelDetectedAt: refuels[1].DetectedAt}} {
			if err := s.SetRefuelCost(ctx, a, v, e); err != nil {
				t.Fatal(err)
			}
			e.WindowAfter, e.WindowBefore = refuels[1].Filled.After, refuels[1].DetectedAt
			if h := read(t); h.Costs[0].OK || h.Costs[1].V != e || len(h.Orphans) != 0 {
				t.Errorf("costs %+v, orphans %+v, want %+v", h.Costs, h.Orphans, e)
			}
		}
		if err := s.SetRefuelCost(ctx, a, v, core.RefuelCost{RefuelDetectedAt: hours(50)}); !errors.Is(err, api.ErrNotFound) {
			t.Errorf("cost of an unknown refuel: %v", err)
		}
		for name, e := range map[string]core.RefuelCost{
			"negative amount": {AmountMinor: -1}, "no litres": {Litres: some(0)}, "long note": {Note: strings.Repeat("é", 501)},
		} {
			e.RefuelDetectedAt = refuels[1].DetectedAt
			if err := s.SetRefuelCost(ctx, a, v, e); err == nil {
				t.Errorf("%s stored", name)
			}
		}
	})
	t.Run("the currency cannot change under a cost", func(t *testing.T) {
		if err := s.SetCurrency(ctx, a, eur); err != nil {
			t.Fatal(err)
		}
		sek, _ := core.CurrencyOf("SEK")
		if err := s.SetCurrency(ctx, a, sek); !errors.Is(err, api.ErrCurrencyInUse) {
			t.Errorf("changed: %v", err)
		}
	})
	t.Run("a rebuild that moves the refuel keeps its cost", func(t *testing.T) {
		moved := refuelsAt(0, 100)
		moved[1].DetectedAt = moved[1].DetectedAt.Add(-10 * time.Minute)
		save(t, time.Time{}, moved...)
		if h := read(t); !h.Costs[1].OK || len(h.Orphans) != 0 {
			t.Fatalf("costs %+v, orphans %+v", h.Costs, h.Orphans)
		}
		// Entered again: the same row, moved to the refuel's detection.
		if err := s.SetRefuelCost(ctx, a, v, core.RefuelCost{RefuelDetectedAt: moved[1].DetectedAt, AmountMinor: 7}); err != nil {
			t.Fatal(err)
		}
		if n := count(ctx, t, s, a, "refuel_costs"); n != 1 || !read(t).Costs[1].V.RefuelDetectedAt.Equal(moved[1].DetectedAt) {
			t.Errorf("%d rows, %+v", n, read(t).Costs)
		}
	})
	t.Run("orphaned, attached, deleted", func(t *testing.T) {
		save(t, time.Time{}, refuelsAt(0, 300)...)
		orphans, err := s.OrphanRefuelCosts(ctx, a)
		if err != nil || len(orphans) != 1 || orphans[0].AmountMinor != 7 || orphans[0].VehicleID != v || orphans[0].EnteredAt.IsZero() ||
			len(read(t).Orphans) != 1 {
			t.Fatalf("orphans %+v, %v", orphans, err)
		}
		id, first, last := orphans[0].ID, hours(1), hours(301)
		if err := s.AttachRefuelCost(ctx, a, id, v, last); err != nil {
			t.Fatal(err)
		}
		if h := read(t); h.Costs[1].V.AmountMinor != 7 || !h.Costs[1].V.WindowAfter.Equal(hours(300)) || len(h.Orphans) != 0 {
			t.Errorf("attached: %+v", h)
		}
		if err := s.AttachRefuelCost(ctx, a, id, v, last); err != nil {
			t.Errorf("attached again: %v", err)
		}
		if err := s.SetRefuelCost(ctx, a, v, core.RefuelCost{RefuelDetectedAt: first, AmountMinor: 1}); err != nil {
			t.Fatal(err)
		}
		if err := s.AttachRefuelCost(ctx, a, id, v, first); !errors.Is(err, api.ErrRefuelHasCost) {
			t.Errorf("attached to a refuel with a cost: %v", err)
		}
		if err := s.AttachRefuelCost(ctx, a, id, v, hours(50)); !errors.Is(err, api.ErrNotFound) {
			t.Errorf("attached to an unknown refuel: %v", err)
		}
		if err := s.DeleteEnteredRefuelCost(ctx, a, id); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteEnteredRefuelCost(ctx, a, id); !errors.Is(err, api.ErrNotFound) {
			t.Errorf("deleted again: %v", err)
		}
		if err := s.AttachRefuelCost(ctx, a, id, v, last); !errors.Is(err, api.ErrNotFound) {
			t.Errorf("attached once deleted: %v", err)
		}
		if err := s.DeleteRefuelCost(ctx, a, v, last); !errors.Is(err, api.ErrNotFound) {
			t.Errorf("deleted the cost of a refuel without one: %v", err)
		}
		if err := s.DeleteRefuelCost(ctx, a, v, first); err != nil || count(ctx, t, s, a, "refuel_costs") != 0 {
			t.Errorf("delete: %v", err)
		}
	})
}

// TestRefuelIsolation extends TestAccountIsolation to the refuels and their costs.
func TestRefuelIsolation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, vb := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	at := refuelsAt(0)[0].DetectedAt
	for _, x := range [][2]string{{a, va}, {b, vb}} {
		if err := s.SaveDerivation(ctx, x[0], x[1], time.Time{}, core.Result{Refuels: refuelsAt(0)}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetRefuelCost(ctx, x[0], x[1], core.RefuelCost{RefuelDetectedAt: at, AmountMinor: 1}); err != nil {
			t.Fatal(err)
		}
	}
	tables := []string{"refuels", "refuel_costs"}
	var costB string
	if err := s.inAccount(ctx, b, func(tx pgx.Tx) error { return tx.QueryRow(ctx, "SELECT id FROM refuel_costs").Scan(&costB) }); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if n := count(ctx, t, s, a, table); n != 1 {
			t.Errorf("account A, %s: %d rows visible, want 1", table, n)
		}
		var n int
		if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("with no account set, %s: %d visible, %v", table, n, err)
		}
		err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE "+table+" SET account_id = $1", b)
			return err
		})
		if err == nil {
			t.Errorf("%s: rows moved to another account", table)
		}
	}
	if h, err := s.Refuels(ctx, a, vb); err != nil || len(h.Refuels) != 0 || len(h.Orphans) != 0 {
		t.Errorf("A reads B's refuels: %+v, %v", h, err)
	}
	if err := s.SaveDerivation(ctx, a, vb, time.Time{}, core.Result{Refuels: refuelsAt(5)}); err == nil {
		t.Error("refuels written to another account's vehicle")
	}
	for name, err := range map[string]error{
		"set":             s.SetRefuelCost(ctx, a, vb, core.RefuelCost{RefuelDetectedAt: at}),
		"delete":          s.DeleteRefuelCost(ctx, a, vb, at),
		"delete by ID":    s.DeleteEnteredRefuelCost(ctx, a, costB),
		"attach B's cost": s.AttachRefuelCost(ctx, a, costB, va, at),
		"attach to B's":   s.AttachRefuelCost(ctx, b, costB, va, at),
	} {
		if !errors.Is(err, api.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, table := range tables {
		if n := count(ctx, t, s, b, table); n != 1 {
			t.Errorf("account B, %s: %d rows left", table, n)
		}
	}
}

// The migrations of the refuels and of the trips' fuel have the history of the vehicles
// whose tank ever held something derived again: an electric Volvo tells an empty one.
func TestFuelMigrationsResetCursors(t *testing.T) {
	for _, migration := range []string{"0077_refuels.sql", "0078_trip_fuel.sql"} {
		t.Run(migration, func(t *testing.T) { testResetsCursors(t, migration) })
	}
}

func testResetsCursors(t *testing.T, migration string) {
	t.Helper()
	s, dbURL := testStore(t)
	ctx := context.Background()
	hybrid, vh := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	electric, ve := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	for _, x := range []struct{ account, vehicle, litres string }{{hybrid, vh, "41.5"}, {electric, ve, "0.0"}} {
		raw := []byte(`{"data":{"fuelAmount":{"unit":"l","value":` + x.litres + `}}}`)
		h, _ := volvo.Fingerprint(raw)
		if _, err := s.SaveSnapshot(ctx, collector.Snapshot{
			AccountID: x.account, VehicleID: x.vehicle, Source: volvo.Source, Endpoint: collector.Endpoint(volvo.Fuel), FetchedAt: t0, Payload: raw, Hash: h,
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveDerivation(ctx, x.account, x.vehicle, time.Time{}, core.Result{Cursor: core.Cursor{Settled: t0, From: t0}}); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := migrations.ReadFile("migrations/" + migration)
	if err != nil {
		t.Fatal(err)
	}
	_, reset, found := strings.Cut(string(sql), "DELETE FROM derivation_cursors")
	if !found {
		t.Fatal("the migration resets no cursor")
	}
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "DELETE FROM derivation_cursors"+reset); err != nil {
		t.Fatal(err)
	}
	if c, err := s.DerivationCursor(ctx, hybrid, vh); err != nil || !c.Settled.IsZero() {
		t.Errorf("hybrid's cursor kept: %+v, %v", c, err)
	}
	if c, err := s.DerivationCursor(ctx, electric, ve); err != nil || !c.Settled.Equal(t0) {
		t.Errorf("electric car's cursor reset: %+v, %v", c, err)
	}
}

// A corrected country is read with the estimates on, follows its refuel through a rebuild,
// and is replaced or deleted wherever it is.
func TestRefuelCountries(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, v := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	save := func(rs ...core.Refuel) {
		t.Helper()
		if err := s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Refuels: rs}); err != nil {
			t.Fatal(err)
		}
	}
	set := func(at time.Time, country string) {
		t.Helper()
		if err := s.SetRefuelCountry(ctx, a, v, at, country); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, rows int, want ...string) {
		t.Helper()
		h, err := s.Refuels(ctx, a, v)
		if err != nil || !slices.Equal(h.Countries, want) || count(ctx, t, s, a, "refuel_countries") != rows {
			t.Errorf("%s: %q, %v, want %q in %d rows", name, h.Countries, err, want, rows)
		}
	}
	refuels := refuelsAt(0, 100)
	save(refuels...)
	set(refuels[1].DetectedAt, "NO")
	check("the estimates off", 1)
	on := core.FuelEstimates{On: true, Country: "SE"}
	if err := s.SetFuelEstimates(ctx, a, on); err != nil {
		t.Fatal(err)
	}
	if h, err := s.Refuels(ctx, a, v); err != nil || h.Estimates != on {
		t.Errorf("estimates %+v, %v", h.Estimates, err)
	}
	check("on", 1, "", "NO")
	refuels[1].DetectedAt = refuels[1].DetectedAt.Add(-10 * time.Minute)
	save(refuels...)
	check("moved", 1, "", "NO")
	set(refuels[1].DetectedAt, "DK")
	check("replaced", 1, "", "DK")
	set(refuels[1].DetectedAt, "")
	set(refuels[1].DetectedAt, "")
	check("deleted", 0, "", "")

	if err := s.SetRefuelCountry(ctx, a, v, hours(50), "SE"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("an unknown refuel: %v", err)
	}
	if err := s.SetRefuelCountry(ctx, b, v, refuels[0].DetectedAt, "SE"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another account's: %v", err)
	}
	if err := s.SetRefuelCountry(ctx, a, v, refuels[0].DetectedAt, "Sweden"); err == nil {
		t.Error("a country that is no code stored")
	}
	set(refuels[0].DetectedAt, "SE")
	if n := count(ctx, t, s, b, "refuel_countries"); n != 0 {
		t.Errorf("another account reads %d", n)
	}
}
