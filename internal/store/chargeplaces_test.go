package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/core"
)

// placesSet are the places set by hand of the charges: a place's ID, "-" outside every
// place, "" none set.
func placesSet(charges []core.Charge) []string {
	out := make([]string, len(charges))
	for i, c := range charges {
		switch m := c.PlaceMark; {
		case !m.OK:
		case !m.V.PlaceID.OK:
			out[i] = "-"
		default:
			out[i] = m.V.PlaceID.V
		}
	}
	return out
}

// A charge's place set by hand is read with it by every reader, survives a rebuild that
// keeps its detection time and follows one that moves it, and goes with its place.
func TestChargePlaces(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, v := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, vb := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	charges := chargesAt(0, 2, 4)
	for _, x := range [][2]string{{a, v}, {b, vb}} {
		if err := s.SaveDerivation(ctx, x[0], x[1], time.Time{}, core.Result{Charges: charges}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveImport(ctx, a, v, nil, []core.Charge{importedCharge("charge-1", t0.Add(-48*time.Hour))}); err != nil {
		t.Fatal(err)
	}
	workID, err := s.CreatePlace(ctx, a, work())
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreatePlace(ctx, b, home(t))
	if err != nil {
		t.Fatal(err)
	}
	at := func(id string) core.Value[core.PlaceMark] {
		return core.Value[core.PlaceMark]{V: core.PlaceMark{PlaceID: core.Value[string]{V: id, OK: true}}, OK: true}
	}
	outside := core.Value[core.PlaceMark]{OK: true}
	set := func(t *testing.T, ref api.EventRef, m core.Value[core.PlaceMark]) {
		t.Helper()
		if err := s.SetChargePlace(ctx, a, v, ref, m); err != nil {
			t.Fatal(err)
		}
	}
	// read lists a's charges, newest first: those at 4, 2, 0 h, then the imported one; and
	// checks that the other readers see the same.
	read := func(t *testing.T) []string {
		t.Helper()
		p, err := s.ListCharges(ctx, a, v, api.EventQuery{})
		if err != nil {
			t.Fatal(err)
		}
		got := placesSet(p.Charges)
		period, err := s.PeriodEvents(ctx, a, v, t0.Add(-72*time.Hour), t0.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		byPeriod := placesSet(period.Charges) // oldest first
		for i, j := 0, len(byPeriod)-1; i < j; i, j = i+1, j-1 {
			byPeriod[i], byPeriod[j] = byPeriod[j], byPeriod[i]
		}
		if !reflect.DeepEqual(byPeriod, got) {
			t.Errorf("the period reads %v, the list %v", byPeriod, got)
		}
		return got
	}
	ref := func(h int) api.EventRef { return api.EventRef{DetectedAt: chargesAt(h)[0].DetectedAt} }
	importedRef := api.EventRef{Source: "aximote", SourceID: "charge-1"}

	t.Run("set, replace, outside, remove", func(t *testing.T) {
		set(t, ref(2), outside)
		set(t, ref(2), at(workID))
		set(t, ref(4), outside)
		set(t, importedRef, at(workID))
		if got := read(t); !reflect.DeepEqual(got, []string{"-", workID, "", workID}) {
			t.Errorf("set: %v", got)
		}
		set(t, importedRef, core.Value[core.PlaceMark]{})
		set(t, importedRef, core.Value[core.PlaceMark]{}) // nothing to remove: no error
		if got := read(t); !reflect.DeepEqual(got, []string{"-", workID, "", ""}) {
			t.Errorf("removed: %v", got)
		}
	})

	t.Run("refused", func(t *testing.T) {
		for name, err := range map[string]error{
			"no charge":               s.SetChargePlace(ctx, a, v, api.EventRef{DetectedAt: hours(50)}, outside),
			"no imported charge":      s.SetChargePlace(ctx, a, v, api.EventRef{Source: "aximote", SourceID: "nope"}, outside),
			"another account's place": s.SetChargePlace(ctx, a, v, ref(0), at(other)),
			"another account's car":   s.SetChargePlace(ctx, b, v, ref(0), outside),
		} {
			if !errors.Is(err, api.ErrNotFound) {
				t.Errorf("%s: err = %v, want ErrNotFound", name, err)
			}
		}
		if got := read(t); got[2] != "" {
			t.Errorf("written anyway: %v", got)
		}
		p, err := s.ListCharges(ctx, b, vb, api.EventQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if got := placesSet(p.Charges); !reflect.DeepEqual(got, []string{"", "", ""}) {
			t.Errorf("b reads a's places: %v", got)
		}
	})

	t.Run("a rebuild keeps them", func(t *testing.T) {
		if err := s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: chargesAt(0, 2, 4)}); err != nil {
			t.Fatal(err)
		}
		if got := read(t); !reflect.DeepEqual(got, []string{"-", workID, "", ""}) {
			t.Errorf("rebuilt: %v", got)
		}
	})

	t.Run("a filter by place follows them", func(t *testing.T) {
		p, err := s.ListCharges(ctx, a, v, api.EventQuery{Place: core.ChargesAt{Group: core.PlaceGroupPlace, PlaceID: workID}})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Charges) != 1 || !p.Charges[0].DetectedAt.Equal(ref(2).DetectedAt) {
			t.Errorf("at workID: %+v", p.Charges)
		}
	})

	t.Run("a rebuild that moves the detection", func(t *testing.T) {
		moved := chargesAt(0, 2, 4)
		for i := range moved {
			moved[i].DetectedAt = moved[i].DetectedAt.Add(time.Minute)
		}
		if err := s.SaveDerivation(ctx, a, v, time.Time{}, core.Result{Charges: moved}); err != nil {
			t.Fatal(err)
		}
		if got := read(t); !reflect.DeepEqual(got, []string{"-", workID, "", ""}) {
			t.Errorf("moved: %v", got)
		}
		// Set again, the charge takes its own, and the moved one is gone.
		err := s.SetChargePlace(ctx, a, v, api.EventRef{DetectedAt: moved[1].DetectedAt}, core.Value[core.PlaceMark]{})
		if err != nil {
			t.Fatal(err)
		}
		if got := read(t); got[1] != "" {
			t.Errorf("removed, the moved one came back: %v", got)
		}
	})

	t.Run("a place deleted takes them", func(t *testing.T) {
		p, err := s.ListCharges(ctx, a, v, api.EventQuery{})
		if err != nil {
			t.Fatal(err)
		}
		set(t, api.EventRef{DetectedAt: p.Charges[2].DetectedAt}, at(workID))
		if err := s.DeletePlace(ctx, a, workID); err != nil {
			t.Fatal(err)
		}
		if got := read(t); !reflect.DeepEqual(got, []string{"-", "", "", ""}) {
			t.Errorf("after the place's deletion: %v", got)
		}
		if n := count(ctx, t, s, a, "charge_places"); n != 1 {
			t.Errorf("%d left, want the one outside", n)
		}
	})

	t.Run("two moved ones overlapping a charge: neither", func(t *testing.T) {
		insert := func(detected time.Time, after, before float64) {
			t.Helper()
			err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `
					INSERT INTO charge_places (account_id, vehicle_id, charge_detected_at, window_after, window_before)
					VALUES ($1, $2, $3, $4, $5)`, a, v, detected, hours(after), hours(before))
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		insert(hours(100), 0.1, 0.5)
		insert(hours(101), 0.5, 0.9)
		if got := read(t); got[2] != "" {
			t.Errorf("guessed: %v", got)
		}
	})
}
