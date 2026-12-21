package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"runsten/internal/api"
	"runsten/internal/core"
)

func optText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func receiptCostError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "charge_costs_import_fingerprint" {
		return api.ErrDuplicateReceipt
	}
	return fmt.Errorf("save entered cost: %w", err)
}

// ReceiptMatchData implements api.ChargeCosts: reads the account's currency, places,
// existing import fingerprints, and the derived charges across all of the account's
// vehicles overlapping [from, to], each paired with its currently attached entered cost,
// from one read-only snapshot.
func (s *Store) ReceiptMatchData(ctx context.Context, accountID string, from, to time.Time) (api.ReceiptMatchData, error) {
	out := api.ReceiptMatchData{Fingerprints: map[string]bool{}}
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		if out.Currency, err = currency(ctx, tx); err != nil {
			return err
		}
		if out.Places, err = queryPlaces(ctx, tx, "TRUE"); err != nil {
			return err
		}
		fpRows, err := tx.Query(ctx, "SELECT import_fingerprint FROM charge_costs WHERE import_fingerprint IS NOT NULL")
		if err != nil {
			return fmt.Errorf("receipt fingerprints: %w", err)
		}
		fps, err := pgx.CollectRows(fpRows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("receipt fingerprints: %w", err)
		}
		for _, fp := range fps {
			out.Fingerprints[fp] = true
		}
		if from.IsZero() || to.IsZero() {
			return nil
		}
		vRows, err := tx.Query(ctx, "SELECT id FROM vehicles ORDER BY created_at, vin")
		if err != nil {
			return fmt.Errorf("vehicles: %w", err)
		}
		vehicles, err := pgx.CollectRows(vRows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("vehicles: %w", err)
		}
		for _, v := range vehicles {
			charges, err := scanCharges(ctx, tx,
				"vehicle_id = $1 AND started_after <= $2 AND ended_before >= $3 ORDER BY started_after, detected_at",
				v, to, from)
			if err != nil {
				return err
			}
			if len(charges) == 0 {
				continue
			}
			all, rows, err := costsFor(ctx, tx, v, charges)
			if err != nil {
				return err
			}
			if err := enrichCharges(ctx, tx, v, api.PricedCharges{Charges: charges, Places: out.Places}); err != nil {
				return err
			}
			attached, _ := core.AttachCosts(all, costsOf(rows))
			for i, c := range charges {
				out.Candidates = append(out.Candidates, api.ReceiptChargeCandidate{
					VehicleID: v,
					Charge:    c,
					Entered:   attached[i],
				})
			}
		}
		return nil
	})
	return out, err
}

// ApplyReceiptCosts implements api.ChargeCosts: writes items atomically in one
// transaction. Either every item is written or none is.
func (s *Store) ApplyReceiptCosts(ctx context.Context, accountID string, items []api.ReceiptApplyItem) (api.ReceiptApplyResult, error) {
	var res api.ReceiptApplyResult
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if err := lockPrices(ctx, tx, accountID); err != nil {
			return err
		}
		for _, item := range items {
			c, ok, err := findCharge(ctx, tx, item.VehicleID, item.Cost.ChargeDetectedAt)
			switch {
			case err != nil:
				return err
			case !ok:
				return api.ErrNotFound
			}
			cur, attached, err := attachedTo(ctx, tx, item.VehicleID, c)
			if err != nil {
				return err
			}
			if attached && !item.Replace {
				return api.ErrChargeHasCost
			}
			e := item.Cost
			if attached {
				_, err = tx.Exec(ctx, `
					UPDATE charge_costs SET charge_detected_at = $2, window_after = $3, window_before = $4,
						amount_minor = $5, energy_kwh = $6, note = $7, import_fingerprint = $8, entered_at = now()
					WHERE id = $1`,
					cur.ID, c.DetectedAt, c.Start.After, c.End.Before, e.AmountMinor, opt(e.EnergyKWh), e.Note, optText(e.ImportFingerprint))
				if err != nil {
					return receiptCostError(err)
				}
				res.Replaced++
			} else {
				_, err = tx.Exec(ctx, `
					INSERT INTO charge_costs (account_id, vehicle_id, charge_detected_at, window_after, window_before,
						amount_minor, energy_kwh, note, import_fingerprint)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
					accountID, item.VehicleID, c.DetectedAt, c.Start.After, c.End.Before, e.AmountMinor, opt(e.EnergyKWh), e.Note, optText(e.ImportFingerprint))
				if err != nil {
					return receiptCostError(err)
				}
			}
			res.Applied++
		}
		return nil
	})
	if err != nil {
		return api.ReceiptApplyResult{}, err
	}
	return res, nil
}
