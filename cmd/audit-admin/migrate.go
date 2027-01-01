package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	auditdb "github.com/lon9/minerva/db/audit"
	"github.com/lon9/minerva/db/auditch"
	"github.com/lon9/minerva/pkg/dbconfig"
)

// migrateMaxConns is enough for the ClickHouse applier, which holds a single
// dedicated connection for its advisory lock and state reads/writes.
const migrateMaxConns = 2

// runMigrate is the `audit-admin migrate` Job (audit-log-design.md 7章): it
// applies Postgres's own schema first, then ClickHouse's, as the migration
// user. Serving processes never do this, because the runtime user has no DDL
// privilege.
//
// Re-running after a failure recovers on its own for the ClickHouse step (a
// version is recorded only after its idempotent DDL succeeded). The Postgres
// step is golang-migrate's, which marks a version dirty before running it, so
// a process killed mid-migration there needs a manual `force` (implementation-
// todo, 既知のギャップ).
//
// It stays away from observability.Init: it is a short-lived Job, and its
// errors (which never carry a DSN) are returned to main, which logs them.
func runMigrate(ctx context.Context, logger *slog.Logger, cfg migrateConfig) error {
	if err := dbconfig.MigrateWithContext(ctx, cfg.DatabaseURL, auditdb.Migrate); err != nil {
		return fmt.Errorf("migrate postgres: %w", err)
	}
	logger.InfoContext(ctx, "audit-admin migrate: postgres schema up to date")

	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, migrateMaxConns, "audit-admin")
	if err != nil {
		return err
	}
	state, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer state.Close()

	chConn, err := auditch.Open(ctx, cfg.ClickHouseMigrateDSN, nil)
	if err != nil {
		return fmt.Errorf("connect clickhouse: %w", err)
	}
	defer func() { _ = chConn.Close() }()

	if err := auditch.Apply(ctx, chConn, state); err != nil {
		return fmt.Errorf("migrate clickhouse: %w", err)
	}
	logger.InfoContext(ctx, "audit-admin migrate: clickhouse schema up to date")
	return nil
}
