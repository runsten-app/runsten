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
// unresolved. An address kept before its source was is OpenStreetMap's.
func (s *Store) Addresses(ctx context.Context, accountID string, cells []core.GeoCell) (map[core.GeoCell]core.Address, error) {
	book, _, err := s.addresses(ctx, accountID, cells, false)
	if err != nil {
		return nil, fmt.Errorf("addresses: %w", err)
	}
	return book, nil
}

// AddressCountries implements api.Addresses: the cells resolved before their country was
// kept are unresolved again, their address kept until the worker's answer. One the worker
// gave up on is no longer waited for, once its last attempt is over.
func (s *Store) AddressCountries(ctx context.Context, accountID string, cells []core.GeoCell) (map[core.GeoCell]core.Address, []core.GeoCell, error) {
	book, waiting, err := s.addresses(ctx, accountID, cells, true)
	if err != nil {
		return nil, nil, fmt.Errorf("addresses with their countries: %w", err)
	}
	return book, waiting, nil
}

// addresses asks for the cells not asked for yet, and with countries again for those whose
// country was not kept, then reads what is known of them and which are still to come. One
// statement reads both: the worker may answer between two, and a cell would then be
// neither known nor waited for.
func (s *Store) addresses(ctx context.Context, accountID string, cells []core.GeoCell, countries bool) (book map[core.GeoCell]core.Address, waiting []core.GeoCell, err error) {
	book = map[core.GeoCell]core.Address{}
	if len(cells) == 0 {
		return book, nil, nil
	}
	lats, lons := latsLons(cells)
	err = s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO geocoded_positions (account_id, lat_e4, lon_e4, requested_at)
			SELECT $1, lat, lon, now() FROM unnest($2::integer[], $3::integer[]) AS c (lat, lon)
			ON CONFLICT DO NOTHING`, accountID, lats, lons); err != nil {
			return err //nolint:wrapcheck // wrapped by the callers
		}
		if countries {
			if _, err := tx.Exec(ctx, `
				UPDATE geocoded_positions g SET resolved_at = NULL, claimed_at = NULL, attempts = 0, requested_at = now()
				FROM unnest($1::integer[], $2::integer[]) AS c (lat, lon)
				WHERE (g.lat_e4, g.lon_e4) = (c.lat, c.lon) AND g.resolved_at IS NOT NULL AND g.country IS NULL`, lats, lons); err != nil {
				return err //nolint:wrapcheck // wrapped by the callers
			}
		}
		p := geocode.DefaultParams()
		rows, err := tx.Query(ctx, `
			SELECT g.lat_e4, g.lon_e4, coalesce(g.address, ''), coalesce(g.source_name, ''),
			  coalesce(g.source_attribution, ''), coalesce(g.source_url, ''), coalesce(g.country, ''),
			  g.resolved_at IS NULL AND (g.attempts < $3 OR coalesce(g.claimed_at > now() - $4::interval, false))
			FROM geocoded_positions g
			JOIN unnest($1::integer[], $2::integer[]) AS c (lat, lon) ON (g.lat_e4, g.lon_e4) = (c.lat, c.lon)`,
			lats, lons, p.MaxAttempts, p.Lease)
		if err != nil {
			return err //nolint:wrapcheck // wrapped by the callers
		}
		var c core.GeoCell
		var a core.Address
		var toCome bool
		src := &a.Source
		_, err = pgx.ForEachRow(rows, []any{&c.LatE4, &c.LonE4, &a.Text, &src.Name, &src.Attribution, &src.URL, &a.Country, &toCome}, func() error {
			if toCome {
				waiting = append(waiting, c)
			}
			if a.Text == "" {
				return nil
			}
			if a.Source.Attribution == "" {
				a.Source = core.OpenStreetMap
			}
			book[c] = a
			return nil
		})
		return err //nolint:wrapcheck // wrapped by the callers
	})
	return book, waiting, err
}

func latsLons(cells []core.GeoCell) (lats, lons []int32) {
	lats, lons = make([]int32, len(cells)), make([]int32, len(cells))
	for i, c := range cells {
		lats[i], lons[i] = c.LatE4, c.LonE4
	}
	return lats, lons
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

// ResolveAddress implements geocode.Store, within the claim's account.
func (s *Store) ResolveAddress(ctx context.Context, c geocode.Claim, address core.Address, at time.Time) error {
	err := s.inAccount(ctx, c.AccountID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE geocoded_positions SET address = $3, resolved_at = $4, claimed_at = NULL,
			  source_name = nullif($5, ''), source_attribution = nullif($6, ''), source_url = nullif($7, ''),
			  country = $8
			WHERE account_id = runsten_current_account() AND lat_e4 = $1 AND lon_e4 = $2`,
			c.Cell.LatE4, c.Cell.LonE4, address.Text, at, address.Source.Name, address.Source.Attribution, address.Source.URL, address.Country)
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
