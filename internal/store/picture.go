package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
)

// SetCustomPicture replaces the owner's PNG, or removes it when data is nil.
func (s *Store) SetCustomPicture(ctx context.Context, accountID, vehicleID string, data []byte) (string, error) {
	var version string
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE vehicles SET custom_picture = $2,
			picture_version = CASE WHEN $2::bytea IS NOT NULL THEN gen_random_uuid() END
			WHERE id = $1 RETURNING coalesce(picture_version::text, '')`, vehicleID, data).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return api.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("set custom picture: %w", err)
		}
		return nil
	})
	return version, err
}

// CustomPicture reads the owner's PNG separately from the vehicle's details.
func (s *Store) CustomPicture(ctx context.Context, accountID, vehicleID string) ([]byte, error) {
	var data []byte
	err := s.inAccount(ctx, accountID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT custom_picture FROM vehicles WHERE id = $1", vehicleID).Scan(&data)
		if errors.Is(err, pgx.ErrNoRows) {
			return api.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("custom picture: %w", err)
		}
		return nil
	})
	return data, err
}
