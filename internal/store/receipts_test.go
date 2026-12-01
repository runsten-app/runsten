package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"runsten/internal/api"
	"runsten/internal/core"
	"runsten/internal/oauth"
)

func TestReceiptsStore(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()

	// Account A with two vehicles (Garage).
	a, err := s.CreateAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	connA, err := s.SaveConnection(ctx, a, oauth.Credentials{AccessToken: "tok-a"})
	if err != nil {
		t.Fatal(err)
	}
	v1, err := s.AddVehicle(ctx, a, connA, "YV1AAAAAAAAAAAAA1")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := s.AddVehicle(ctx, a, connA, "YV1AAAAAAAAAAAAA2")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetCurrency(ctx, a, eur); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePlace(ctx, a, home(t)); err != nil {
		t.Fatal(err)
	}

	c1 := chargesAt(0, 4) // two charges on v1 (hours 0..1 and 4..5)
	c2 := chargesAt(2)    // one charge on v2 (hours 2..3)
	if err := s.SaveDerivation(ctx, a, v1, time.Time{}, core.Result{Charges: c1}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDerivation(ctx, a, v2, time.Time{}, core.Result{Charges: c2}); err != nil {
		t.Fatal(err)
	}

	// Zero bounds return currency/places/fingerprints with no candidates.
	empty, err := s.ReceiptMatchData(ctx, a, time.Time{}, time.Time{})
	if err != nil || !empty.Currency.OK || empty.Currency.V != eur || len(empty.Places) != 1 || len(empty.Candidates) != 0 {
		t.Fatalf("empty window match data = %+v, %v", empty, err)
	}

	// Window [0h, 3h] finds c1[0] (v1) and c2[0] (v2), excluding c1[1] (4h..5h).
	data, err := s.ReceiptMatchData(ctx, a, hours(0), hours(3))
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Candidates) != 2 {
		t.Fatalf("candidates = %d, want 2: %+v", len(data.Candidates), data.Candidates)
	}

	// Apply costs across both vehicles atomically.
	fp1, fp2 := "fp-session-1", "fp-session-2"
	res, err := s.ApplyReceiptCosts(ctx, a, []api.ReceiptApplyItem{
		{
			VehicleID: v1,
			Cost: core.EnteredCost{
				ChargeDetectedAt:  c1[0].DetectedAt,
				AmountMinor:       1842,
				EnergyKWh:         some(31.45),
				Note:              "EnBW — DC",
				ImportFingerprint: fp1,
			},
		},
		{
			VehicleID: v2,
			Cost: core.EnteredCost{
				ChargeDetectedAt:  c2[0].DetectedAt,
				AmountMinor:       950,
				EnergyKWh:         some(20.0),
				Note:              "IONITY",
				ImportFingerprint: fp2,
			},
		},
	})
	if err != nil || res.Applied != 2 || res.Replaced != 0 {
		t.Fatalf("apply = %+v, %v; want applied=2 replaced=0", res, err)
	}

	// ReceiptMatchData now returns both fingerprints and the attached entered costs.
	data, err = s.ReceiptMatchData(ctx, a, hours(0), hours(3))
	if err != nil {
		t.Fatal(err)
	}
	if !data.Fingerprints[fp1] || !data.Fingerprints[fp2] {
		t.Errorf("fingerprints = %v, want %q and %q", data.Fingerprints, fp1, fp2)
	}
	for _, cand := range data.Candidates {
		if !cand.Entered.OK || cand.Entered.V.ImportFingerprint == "" {
			t.Errorf("candidate missing attached cost/fingerprint: %+v", cand)
		}
	}

	// Conflict without Replace rolls back the entire transaction (c1[1] is NOT written).
	_, err = s.ApplyReceiptCosts(ctx, a, []api.ReceiptApplyItem{
		{
			VehicleID: v1,
			Cost:      core.EnteredCost{ChargeDetectedAt: c1[1].DetectedAt, AmountMinor: 500, ImportFingerprint: "fp-rollback"},
		},
		{
			VehicleID: v1,
			Cost:      core.EnteredCost{ChargeDetectedAt: c1[0].DetectedAt, AmountMinor: 1900, ImportFingerprint: "fp-conflict"},
			Replace:   false,
		},
	})
	if !errors.Is(err, api.ErrChargeHasCost) {
		t.Fatalf("conflict without replace = %v, want ErrChargeHasCost", err)
	}
	if got, _ := s.EnteredCosts(ctx, a, v1); len(got) != 1 {
		t.Fatalf("expected rollback, v1 entered costs = %+v", got)
	}

	// Duplicate fingerprint on another charge fails with ErrDuplicateReceipt.
	_, err = s.ApplyReceiptCosts(ctx, a, []api.ReceiptApplyItem{
		{
			VehicleID: v1,
			Cost:      core.EnteredCost{ChargeDetectedAt: c1[1].DetectedAt, AmountMinor: 500, ImportFingerprint: fp1},
		},
	})
	if !errors.Is(err, api.ErrDuplicateReceipt) {
		t.Fatalf("duplicate fingerprint = %v, want ErrDuplicateReceipt", err)
	}

	// Replace: true updates existing cost and counts Replaced=1.
	res, err = s.ApplyReceiptCosts(ctx, a, []api.ReceiptApplyItem{
		{
			VehicleID: v1,
			Cost:      core.EnteredCost{ChargeDetectedAt: c1[0].DetectedAt, AmountMinor: 1900, ImportFingerprint: "fp-updated"},
			Replace:   true,
		},
	})
	if err != nil || res.Applied != 1 || res.Replaced != 1 {
		t.Fatalf("replace = %+v, %v; want applied=1 replaced=1", res, err)
	}

	// Deleting the entered cost frees its fingerprint for re-import.
	if err := s.DeleteChargeCost(ctx, a, v1, c1[0].DetectedAt); err != nil {
		t.Fatal(err)
	}
	res, err = s.ApplyReceiptCosts(ctx, a, []api.ReceiptApplyItem{
		{
			VehicleID: v1,
			Cost:      core.EnteredCost{ChargeDetectedAt: c1[0].DetectedAt, AmountMinor: 1900, ImportFingerprint: "fp-updated"},
		},
	})
	if err != nil || res.Applied != 1 || res.Replaced != 0 {
		t.Fatalf("re-import after delete = %+v, %v", res, err)
	}

	// Editing an imported cost's note by hand preserves its stored import_fingerprint.
	if err := s.SetChargeCost(ctx, a, v1, core.EnteredCost{
		ChargeDetectedAt: c1[0].DetectedAt,
		AmountMinor:      1900,
		Note:             "Edited note by hand",
	}); err != nil {
		t.Fatalf("manual edit of imported cost: %v", err)
	}
	afterEdit, err := s.ReceiptMatchData(ctx, a, hours(0), hours(3))
	if err != nil {
		t.Fatal(err)
	}
	if !afterEdit.Fingerprints["fp-updated"] {
		t.Errorf("manual edit erased import_fingerprint: %v", afterEdit.Fingerprints)
	}

	// Account isolation (RLS): account B has its own fingerprint namespace and cannot touch A.
	b, vb := newVehicle(t, s, "tok-b", "YV1BBBBBBBBBBBBB1")
	cb := chargesAt(0)
	if err := s.SaveDerivation(ctx, b, vb, time.Time{}, core.Result{Charges: cb}); err != nil {
		t.Fatal(err)
	}
	bData, err := s.ReceiptMatchData(ctx, b, hours(0), hours(5))
	if err != nil {
		t.Fatal(err)
	}
	if len(bData.Fingerprints) != 0 || len(bData.Candidates) != 1 || bData.Candidates[0].VehicleID != vb {
		t.Errorf("account B leaked account A data: %+v", bData)
	}
	// Same fingerprint in account B is allowed (per-account unique index).
	if _, err := s.ApplyReceiptCosts(ctx, b, []api.ReceiptApplyItem{
		{VehicleID: vb, Cost: core.EnteredCost{ChargeDetectedAt: cb[0].DetectedAt, AmountMinor: 1900, ImportFingerprint: "fp-updated"}},
	}); err != nil {
		t.Errorf("same fingerprint in another account failed: %v", err)
	}
	// Targeting account A's vehicle from account B returns ErrNotFound.
	if _, err := s.ApplyReceiptCosts(ctx, b, []api.ReceiptApplyItem{
		{VehicleID: v1, Cost: core.EnteredCost{ChargeDetectedAt: c1[1].DetectedAt, AmountMinor: 100}},
	}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("cross-account apply = %v, want ErrNotFound", err)
	}
}
