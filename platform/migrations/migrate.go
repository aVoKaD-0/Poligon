package migrations

import (
	"context"
	"embed"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var files embed.FS

var steps = [...]string{"001_initial.sql", "002_password_accounts.sql", "003_email_accounts.sql", "004_accounts_v2.sql", "005_tester.sql", "006_delivery.sql"}

const Version = len(steps)

func Apply(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(70697000)"); err != nil {
		return err
	}
	var exists bool
	if err = tx.QueryRow(ctx, "SELECT to_regclass('public.schema_migrations') IS NOT NULL").Scan(&exists); err != nil {
		return err
	}
	var version int
	if exists {
		if err = tx.QueryRow(ctx, "SELECT coalesce(max(version),0) FROM schema_migrations").Scan(&version); err != nil {
			return err
		}
		if version < 1 || version > Version {
			return errors.New("unsupported database schema version")
		}
	}
	for _, step := range steps[version:] {
		sql, err := files.ReadFile(step)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
