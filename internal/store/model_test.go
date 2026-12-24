package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/core"
)

// TestVehicleModel checks the columns of the user's choice: written, read with the
// vehicle, cleared, and confined to the account like the rest of the row.
func TestVehicleModel(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, vb := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	model := func(account, vehicle string) (string, core.Value[float64]) {
		t.Helper()
		v, ok, err := s.Vehicle(ctx, account, vehicle)
		if err != nil || !ok {
			t.Fatalf("vehicle %s: %v, %v", vehicle, ok, err)
		}
		return v.VariantID, v.ACMaxKW
	}

	if id, kw := model(a, va); id != "" || kw.OK {
		t.Errorf("a new vehicle: %q, %+v", id, kw)
	}
	for _, tt := range []struct {
		name    string
		variant string
		charger core.Value[float64]
	}{
		{"a variant and a charger", "ex30-er-2024", core.Value[float64]{V: 11, OK: true}},
		{"a variant only", "ex30-twin-2024", core.Value[float64]{}},
		{"a charger only", "", core.Value[float64]{V: 22, OK: true}},
		{"back to the recognition", "", core.Value[float64]{}},
	} {
		if err := s.SetVehicleModel(ctx, a, va, tt.variant, tt.charger); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if id, kw := model(a, va); id != tt.variant || kw != tt.charger {
			t.Errorf("%s: read %q, %+v", tt.name, id, kw)
		}
	}
	// The list reads them too, each vehicle its own.
	if err := s.SetVehicleModel(ctx, a, va, "xc40-twin-2021", core.Value[float64]{V: 11, OK: true}); err != nil {
		t.Fatal(err)
	}
	vs, err := s.Vehicles(ctx, a)
	if err != nil || len(vs) != 1 || vs[0].VariantID != "xc40-twin-2021" || vs[0].ACMaxKW.V != 11 {
		t.Errorf("vehicles = %+v, %v", vs, err)
	}

	t.Run("another account's vehicle is not found, nor written", func(t *testing.T) {
		err := s.SetVehicleModel(ctx, a, vb, "ex30-er-2024", core.Value[float64]{V: 22, OK: true})
		if !errors.Is(err, api.ErrNotFound) {
			t.Errorf("write to B's vehicle: %v", err)
		}
		if id, kw := model(b, vb); id != "" || kw.OK {
			t.Errorf("B's vehicle written: %q, %+v", id, kw)
		}
		// Without the store's filter either: RLS hides the row.
		err = s.inAccount(ctx, a, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, "UPDATE vehicles SET variant_id = 'x', ac_max_kw = 7 WHERE id = $1", vb)
			if err == nil && tag.RowsAffected() != 0 {
				t.Error("B's vehicle updated")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.Vehicle(ctx, b, va); ok || err != nil {
			t.Errorf("B reads A's vehicle: %v, %v", ok, err)
		}
	})
	t.Run("the columns refuse what no choice is", func(t *testing.T) {
		for _, sql := range []string{
			"UPDATE vehicles SET variant_id = '' WHERE id = $1",
			"UPDATE vehicles SET ac_max_kw = 0 WHERE id = $1",
		} {
			err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, sql, va)
				return err
			})
			if err == nil {
				t.Errorf("%s: accepted", sql)
			}
		}
	})
}

// TestVariantInEffect checks the copy of the variant in effect: written, cleared, and
// confined to the account.
func TestVariantInEffect(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, vb := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	inEffect := func(account, vehicle string) *string {
		t.Helper()
		var id *string
		err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT variant_in_effect FROM vehicles WHERE id = $1", vehicle).Scan(&id)
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	if id := inEffect(a, va); id != nil {
		t.Errorf("a new vehicle: %q", *id)
	}
	for _, want := range []string{"ex30-er-2024", "ex30-er-2024", "ex30-lfp-2024"} {
		if err := s.SetVariantInEffect(ctx, a, va, want); err != nil {
			t.Fatal(err)
		}
		if id := inEffect(a, va); id == nil || *id != want {
			t.Errorf("written %q, read %v", want, id)
		}
	}
	if err := s.SetVariantInEffect(ctx, a, va, ""); err != nil {
		t.Fatal(err)
	}
	if id := inEffect(a, va); id != nil {
		t.Errorf("cleared, read %q", *id)
	}
	if err := s.SetVariantInEffect(ctx, a, vb, "ex30-er-2024"); err != nil {
		t.Fatalf("B's vehicle from A: %v", err)
	}
	if id := inEffect(b, vb); id != nil {
		t.Errorf("B's vehicle written from A: %q", *id)
	}
	err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE vehicles SET variant_in_effect = '' WHERE id = $1", va)
		return err
	})
	if err == nil {
		t.Error("an empty variant accepted")
	}
}

// TestVehicleModelResetsDerivation checks that a new variant deletes the vehicle's
// derivation cursor, for its energies to be derived again on its net capacity, while a
// new charger, which only the costs read, keeps it.
func TestVehicleModelResetsDerivation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	settled := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	derived := func() {
		t.Helper()
		if err := s.SaveDerivation(ctx, a, va, time.Time{}, core.Result{Cursor: core.Cursor{Settled: settled, From: settled}}); err != nil {
			t.Fatal(err)
		}
	}
	cursor := func() bool {
		t.Helper()
		c, err := s.DerivationCursor(ctx, a, va)
		if err != nil {
			t.Fatal(err)
		}
		return !c.Settled.IsZero()
	}
	ex30 := core.Value[float64]{V: 11, OK: true}
	for _, tt := range []struct {
		name    string
		variant string
		charger core.Value[float64]
		kept    bool
	}{
		{"a variant chosen", "ex30-er-2024", core.Value[float64]{}, false},
		{"the same variant, a charger stated", "ex30-er-2024", ex30, true},
		{"another variant", "ex30-lfp-2024", ex30, false},
		{"back to the recognition", "", core.Value[float64]{}, false},
		{"still the recognition", "", core.Value[float64]{}, true},
	} {
		derived()
		if err := s.SetVehicleModel(ctx, a, va, tt.variant, tt.charger); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got := cursor(); got != tt.kept {
			t.Errorf("%s: cursor kept %v, want %v", tt.name, got, tt.kept)
		}
	}
}

// TestVehicleAlias checks the alias: written, read with the vehicle and the list,
// removed, refused when no name, and confined to the account.
func TestVehicleAlias(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, vb := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	alias := func(account, vehicle string) string {
		t.Helper()
		v, ok, err := s.Vehicle(ctx, account, vehicle)
		if err != nil || !ok {
			t.Fatalf("vehicle %s: %v, %v", vehicle, ok, err)
		}
		return v.Alias
	}

	if got := alias(a, va); got != "" {
		t.Errorf("a new vehicle: %q", got)
	}
	for _, want := range []string{"Fleet car 12", "Été", ""} {
		if err := s.SetVehicleAlias(ctx, a, va, want); err != nil {
			t.Fatalf("%q: %v", want, err)
		}
		if got := alias(a, va); got != want {
			t.Errorf("read %q, want %q", got, want)
		}
	}
	if err := s.SetVehicleAlias(ctx, a, va, "Pool car"); err != nil {
		t.Fatal(err)
	}
	if vs, err := s.Vehicles(ctx, a); err != nil || len(vs) != 1 || vs[0].Alias != "Pool car" {
		t.Errorf("vehicles = %+v, %v", vs, err)
	}

	if err := s.SetVehicleAlias(ctx, a, vb, "Theirs"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("write to B's vehicle: %v", err)
	}
	if got := alias(b, vb); got != "" {
		t.Errorf("B's vehicle written: %q", got)
	}
	for _, bad := range []string{"", " padded", strings.Repeat("a", api.MaxAlias+1)} {
		err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE vehicles SET alias = $2 WHERE id = $1", va, bad)
			return err
		})
		if err == nil {
			t.Errorf("alias %q stored", bad)
		}
	}
	if err := s.SetVehicleAlias(ctx, a, va, strings.Repeat("é", api.MaxAlias)); err != nil {
		t.Errorf("forty characters: %v", err)
	}
}

// TestVehicleIdleBeforeSleep checks the idle time before sleep: written, read with the
// vehicle, the list and Targets, reset to NULL, refused out of bounds, and confined to
// the account.
func TestVehicleIdleBeforeSleep(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, vb := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	idle := func(account, vehicle string) int {
		t.Helper()
		v, ok, err := s.Vehicle(ctx, account, vehicle)
		if err != nil || !ok {
			t.Fatalf("vehicle %s: %v, %v", vehicle, ok, err)
		}
		return v.IdleBeforeSleepMinutes
	}
	targetIdle := func(vehicle string) time.Duration {
		t.Helper()
		ts, err := s.Targets(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, tg := range ts {
			if tg.VehicleID == vehicle {
				return tg.IdleBeforeSleep
			}
		}
		t.Fatalf("vehicle %s not in targets", vehicle)
		return 0
	}

	if got := idle(a, va); got != 0 || targetIdle(va) != 0 {
		t.Errorf("a new vehicle: %d, target %v", got, targetIdle(va))
	}
	for _, want := range []int{api.MinIdleBeforeSleepMinutes, 10, api.MaxIdleBeforeSleepMinutes, 0} {
		if err := s.SetVehicleIdleBeforeSleep(ctx, a, va, want); err != nil {
			t.Fatalf("%d: %v", want, err)
		}
		if got := idle(a, va); got != want {
			t.Errorf("read %d, want %d", got, want)
		}
		if got := targetIdle(va); got != time.Duration(want)*time.Minute {
			t.Errorf("target %v, want %dm", got, want)
		}
	}
	if err := s.SetVehicleIdleBeforeSleep(ctx, a, va, 12); err != nil {
		t.Fatal(err)
	}
	if vs, err := s.Vehicles(ctx, a); err != nil || len(vs) != 1 || vs[0].IdleBeforeSleepMinutes != 12 {
		t.Errorf("vehicles = %+v, %v", vs, err)
	}

	if err := s.SetVehicleIdleBeforeSleep(ctx, a, vb, 10); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("write to B's vehicle: %v", err)
	}
	if got := idle(b, vb); got != 0 {
		t.Errorf("B's vehicle written: %d", got)
	}
	for _, bad := range []int{0, 2, 31, -1} {
		err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE vehicles SET idle_before_sleep_minutes = $2 WHERE id = $1", va, bad)
			return err
		})
		if err == nil {
			t.Errorf("idle_before_sleep_minutes %d stored", bad)
		}
	}
}

func TestCapacityWhenNew(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, va := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	kwh := 76.5
	if err := s.SetCapacityWhenNew(ctx, b, va, &kwh); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("cross-account write: %v", err)
	}
	for _, value := range []*float64{&kwh, nil} {
		if err := s.SetCapacityWhenNew(ctx, a, va, value); err != nil {
			t.Fatal(err)
		}
		v, ok, err := s.Vehicle(ctx, a, va)
		if err != nil || !ok || !reflect.DeepEqual(v.CapacityWhenNewKWh, value) {
			t.Fatalf("read: %+v, %v", v, err)
		}
	}
}
