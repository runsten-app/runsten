package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var migrations embed.FS

// createAppRole creates the role the application runs as, and grants it to the migrations'
// user, as 0001_init.sql does, outside the migrations' transaction. A role is the
// cluster's, not the database's, and the migrations' lock is the database's: two
// databases of one cluster migrated at once (the tests' packages, each its own) would
// both create it, and the second would fail. Each step is skipped when done, and a
// concurrent one is let through; on a cluster where the role exists, it does nothing.
const createAppRole = `DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'runsten_app') THEN
    BEGIN
      CREATE ROLE runsten_app NOLOGIN;
    EXCEPTION WHEN duplicate_object OR unique_violation THEN NULL;
    END;
  END IF;
  IF NOT pg_has_role(current_user, 'runsten_app', 'MEMBER') THEN
    BEGIN
      EXECUTE format('GRANT runsten_app TO %I', current_user);
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
  END IF;
END $$`

// Migrations names the migrations the binary embeds, in the order Migrate applies them,
// as schema_migrations records them (migrations/0001_init.sql): one embedded but not
// recorded is pending.
func Migrations() ([]string, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	sort.Strings(names)
	return names, nil
}

// Migrate applies pending migrations in file name order, within a single
// transaction. It connects as the databaseURL user, who becomes the owner of the
// tables.
func Migrate(ctx context.Context, databaseURL string) (applied []string, err error) {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("database connection: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	if _, err := conn.Exec(ctx, createAppRole); err != nil {
		return nil, fmt.Errorf("role runsten_app: %w", err)
	}

	names, err := Migrations()
	if err != nil {
		return nil, err
	}

	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		// Lock: two instances starting together do not migrate at the same time.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('runsten_migrate'))"); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return fmt.Errorf("schema_migrations: %w", err)
		}
		for _, name := range names {
			var done bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM schema_migrations WHERE name = $1)", name).Scan(&done); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if done {
				continue
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			// Without arguments, Exec uses the simple protocol, which allows multiple statements.
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			applied = append(applied, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("migration: %w", err)
	}
	return applied, nil
}
