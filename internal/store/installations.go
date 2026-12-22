package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"runsten/internal/api"
	"runsten/internal/core"
)

// Installations omits both credential identifiers and setup secrets.
func (s *Store) Installations(ctx context.Context, account string) ([]api.ChargerInstallation, error) {
	out := []api.ChargerInstallation{}
	err := s.readInAccount(ctx, account, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id,i.place_id,i.name,i.source,
 CASE WHEN i.writer LIKE 'grant:%' OR EXISTS (
   SELECT 1 FROM api_tokens t WHERE t.account_id=i.account_id AND t.id::text=i.writer
   AND (t.expires_at IS NULL OR t.expires_at>now()) AND 'measurements:write'=ANY(t.scopes)
 ) THEN 'paired' WHEN i.expires_at>now() THEN 'pending' ELSE 'inactive' END,i.received
 FROM charger_installations i ORDER BY i.name,i.id`)
		if err != nil {
			return fmt.Errorf("listing installations: %w", err)
		}
		var x api.ChargerInstallation
		_, err = pgx.ForEachRow(rows, []any{&x.ID, &x.Place, &x.Name, &x.Source, &x.Status, &x.Received}, func() error { out = append(out, x); return nil })
		return err //nolint:wrapcheck // wrapped by readInAccount
	})
	return out, err
}

// ChangeInstallation preserves the writer and pending code on rename.
func (s *Store) ChangeInstallation(ctx context.Context, account string, b api.InstallationChange) (string, error) {
	var raw [32]byte
	rand.Read(raw[:])
	secret := hex.EncodeToString(raw[:])
	digest := sha256.Sum256([]byte(secret))
	var id, place string
	err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
		var row pgx.Row
		switch b.Action {
		case "create":
			row = tx.QueryRow(ctx, `INSERT INTO charger_installations(account_id,place_id,name,source,pairing_hash,expires_at)
 VALUES ($1,$2,$3,$4,$5,now()+interval '15 minutes') RETURNING id,place_id`, account, b.Place, b.Name, b.Source, digest[:])
		case "rename":
			row = tx.QueryRow(ctx, `UPDATE charger_installations SET name=$3 WHERE account_id=$1 AND id=$2 RETURNING id,place_id`, account, b.ID, b.Name)
		case "remove":
			row = tx.QueryRow(ctx, `DELETE FROM charger_installations WHERE account_id=$1 AND id=$2 RETURNING id,place_id`, account, b.ID)
		case "rotate", "revoke":
			if _, err := tx.Exec(ctx, `SELECT 1 FROM charger_installations WHERE id=$1 FOR UPDATE`, b.ID); err != nil {
				return fmt.Errorf("locking charger: %w", err)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM charger_power WHERE installation_id=$1`, b.ID); err != nil {
				return fmt.Errorf("clearing power: %w", err)
			}
			row = tx.QueryRow(ctx, `UPDATE charger_installations SET writer=NULL,pairing_hash=CASE WHEN $3 THEN $4::bytea END,
 expires_at=CASE WHEN $3 THEN now()+interval '15 minutes' END WHERE account_id=$1 AND id=$2 RETURNING id,place_id`, account, b.ID, b.Action == "rotate", digest[:])
		default:
			return api.ErrNotFound
		}
		return row.Scan(&id, &place) //nolint:wrapcheck // wrapped by inAccount
	})
	var pg *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "23503" {
		return "", api.ErrNotFound
	}
	if err != nil || (b.Action != "create" && b.Action != "rotate") {
		return "", err
	}
	return place + "." + id + "." + secret, nil
}

// PairInstallation consumes the code atomically. The unique constraint also
// arbitrates concurrent claims on different installations by the same writer.
func (s *Store) PairInstallation(ctx context.Context, account, writer, source, id, place, secret string) error {
	if writer == "" {
		return api.ErrNotFound
	}
	digest := sha256.Sum256([]byte(secret))
	err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
		// A personal token may have been deleted since authentication. Lock
		// it through commit. Extensions own the lifetime of grant: credentials.
		if !strings.HasPrefix(writer, "grant:") {
			live, err := tx.Exec(ctx, `SELECT 1 FROM api_tokens WHERE id::text=$1
            AND (expires_at IS NULL OR expires_at>clock_timestamp()) AND 'measurements:write'=ANY(scopes) FOR SHARE`, writer)
			if err != nil {
				return fmt.Errorf("checking pairing token: %w", err)
			}
			if live.RowsAffected() != 1 {
				return api.ErrNotFound
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE charger_installations SET writer=$1,pairing_hash=NULL,expires_at=NULL
 WHERE account_id=$2 AND source=$3 AND id::text=$4 AND place_id::text=$5
 AND writer IS NULL AND expires_at>clock_timestamp() AND pairing_hash=$6`, writer, account, source, id, place, digest[:])
		if err != nil {
			return fmt.Errorf("binding credential: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return api.ErrNotFound
		}
		return nil
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return api.ErrNotFound
	}
	return err
}

// Serialize owner and token mutations even when the key is still absent.
// Otherwise an owner could insert a reading at another place between the
// authorization check and the upsert. Hold the binding through commit too.
func lockMeasurement(ctx context.Context, tx pgx.Tx, account, writer string, k core.MeasurementKey, place string) error {
	key := "measurement:" + account + ":" + k.Source + ":" + k.Instance + ":" + k.ExternalKey
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		return fmt.Errorf("locking measurement: %w", err)
	}
	if writer == "" {
		return nil
	}
	tag, err := tx.Exec(ctx, `SELECT 1 FROM charger_installations i
    WHERE i.writer=$1 AND i.source=$2 AND i.id::text=$3 AND ($4='' OR i.place_id::text=$4)
    AND NOT EXISTS (SELECT 1 FROM charging_measurements m
      WHERE m.account_id=i.account_id AND m.source=$2 AND m.instance=$3 AND m.external_key=$5
      AND m.place_id IS DISTINCT FROM i.place_id) FOR NO KEY UPDATE OF i`, writer, k.Source, k.Instance, place, k.ExternalKey)
	if err != nil {
		return fmt.Errorf("checking installation: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return api.ErrNotFound
	}
	return nil
}
