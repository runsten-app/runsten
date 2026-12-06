package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/core"
	"runsten/internal/geocode"
)

// Addresses implements api.Addresses: the addresses known of the cells, of the account,
// with their sources, and a request for those not asked for yet, which the geocoding
// worker then resolves. A cell whose geocoder knew no address is left out, as one still
// unresolved. An address kept before its source was is OpenStreetMap's. An account that
// turned the addresses off has none, and asks for none.
func (s *Store) Addresses(ctx context.Context, accountID string, cells []core.GeoCell) (map[core.GeoCell]core.Address, error) {
	out := map[core.GeoCell]core.Address{}
	if len(cells) == 0 {
		return out, nil
	}
	lats, lons := make([]int32, len(cells)), make([]int32, len(cells))
	for i, c := range cells {
		lats[i], lons[i] = c.LatE4, c.LonE4
	}
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if off, err := addressesOff(ctx, tx); err != nil || off {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO geocoded_positions (account_id, lat_e4, lon_e4, requested_at)
			SELECT $1, lat, lon, now() FROM unnest($2::integer[], $3::integer[]) AS c (lat, lon)
			ON CONFLICT DO NOTHING`, accountID, lats, lons); err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		rows, err := tx.Query(ctx, `
			SELECT g.lat_e4, g.lon_e4, g.address, coalesce(g.source_name, ''),
			  coalesce(g.source_attribution, ''), coalesce(g.source_url, '')
			FROM geocoded_positions g
			JOIN unnest($1::integer[], $2::integer[]) AS c (lat, lon) ON (g.lat_e4, g.lon_e4) = (c.lat, c.lon)
			WHERE g.address <> ''`, lats, lons)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by inAccount
		}
		var c core.GeoCell
		var a core.Address
		src := &a.Source
		_, err = pgx.ForEachRow(rows, []any{&c.LatE4, &c.LonE4, &a.Text, &src.Name, &src.Attribution, &src.URL}, func() error {
			if a.Source.Attribution == "" {
				a.Source = core.OpenStreetMap
			}
			out[c] = a
			return nil
		})
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	if err != nil {
		return nil, fmt.Errorf("addresses: %w", err)
	}
	return out, nil
}

// addressesOff tells whether the account turned the addresses of its positions off.
func addressesOff(ctx context.Context, tx pgx.Tx) (bool, error) {
	var off bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM address_opt_outs)").Scan(&off); err != nil {
		return false, fmt.Errorf("addresses turned off: %w", err)
	}
	return off, nil
}

// AddressesEnabled implements api.Addresses: on unless the account turned them off.
func (s *Store) AddressesEnabled(ctx context.Context, accountID string) (bool, error) {
	var off bool
	err := s.readInAccount(ctx, accountID, func(tx pgx.Tx) error {
		var err error
		off, err = addressesOff(ctx, tx)
		return err
	})
	return !off, err
}

// SetAddressesEnabled implements api.Addresses. Off, the account's addresses are deleted
// with the requests not resolved yet, and the claims pass over the account (a read racing
// the turning off may ask for a cell again: it is never claimed); back on, its positions
// are asked for again by the next reads, as new ones.
func (s *Store) SetAddressesEnabled(ctx context.Context, accountID string, on bool) error {
	return s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if on {
			if _, err := tx.Exec(ctx, "DELETE FROM address_opt_outs"); err != nil {
				return fmt.Errorf("turning the addresses on: %w", err)
			}
			return nil
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO address_opt_outs (account_id, set_at) VALUES ($1, now()) ON CONFLICT DO NOTHING`,
			accountID); err != nil {
			return fmt.Errorf("turning the addresses off: %w", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM geocoded_positions"); err != nil {
			return fmt.Errorf("deleting the addresses: %w", err)
		}
		return nil
	})
}

// ClaimGeocoding implements geocode.Store, across the accounts.
func (s *Store) ClaimGeocoding(ctx context.Context, at time.Time, lease time.Duration, maxAttempts int) (geocode.Claim, bool, error) {
	var c geocode.Claim
	err := s.pool.QueryRow(ctx, "SELECT account_id, lat_e4, lon_e4 FROM runsten_claim_geocoding($1, $2, $3)",
		at, lease, maxAttempts).Scan(&c.AccountID, &c.Cell.LatE4, &c.Cell.LonE4)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return c, false, nil
	case err != nil:
		return c, false, fmt.Errorf("claiming a position to geocode: %w", err)
	}
	return c, true, nil
}

// ResolveAddress implements geocode.Store, within the claim's account: nothing is written
// once the account turned the addresses off.
func (s *Store) ResolveAddress(ctx context.Context, c geocode.Claim, address core.Address, at time.Time) error {
	err := s.inAccount(ctx, c.AccountID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE geocoded_positions SET address = $3, resolved_at = $4, claimed_at = NULL,
			  source_name = nullif($5, ''), source_attribution = nullif($6, ''), source_url = nullif($7, '')
			WHERE account_id = runsten_current_account() AND lat_e4 = $1 AND lon_e4 = $2
			  AND NOT EXISTS (SELECT FROM address_opt_outs)`,
			c.Cell.LatE4, c.Cell.LonE4, address.Text, at, address.Source.Name, address.Source.Attribution, address.Source.URL)
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	if err != nil {
		return fmt.Errorf("resolving an address: %w", err)
	}
	return nil
}

// ReleaseGeocoding implements geocode.Store, within the claim's account: the cell is
// claimable again at once, the attempt its claim counted taken back.
func (s *Store) ReleaseGeocoding(ctx context.Context, c geocode.Claim) error {
	err := s.inAccount(ctx, c.AccountID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE geocoded_positions SET claimed_at = NULL, attempts = greatest(attempts - 1, 0)
			WHERE account_id = runsten_current_account() AND lat_e4 = $1 AND lon_e4 = $2
			  AND resolved_at IS NULL AND claimed_at IS NOT NULL`,
			c.Cell.LatE4, c.Cell.LonE4)
		return err //nolint:wrapcheck // wrapped by inAccount
	})
	if err != nil {
		return fmt.Errorf("giving back a position to geocode: %w", err)
	}
	return nil
}
