package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/auditch"
	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/services/audit"
)

// pruneMaxConns is enough for the metadata reads one run makes, one project at a time.
const pruneMaxConns = 2

// pruneConfig is the `audit-admin prune` Job's wiring. It is separate from
// config because this Job alone holds the pruning credential, which can drop
// partitions and, as ClickHouse cannot restrict it further, delete rows
// (audit-log-design.md 4.4節). It needs neither Storage nor the signing key.
type pruneConfig struct {
	// DatabaseURL (AUDIT_ADMIN_DATABASE_URL) is the Postgres metadata database:
	// retention policies and archive runs.
	DatabaseURL string

	// ClickHouseDSN (AUDIT_CLICKHOUSE_DSN) is the runtime user, used only to
	// read which projects have rows in a partition and how recent they are.
	ClickHouseDSN string

	// ClickHousePruneDSN (AUDIT_CLICKHOUSE_PRUNE_DSN) is the pruning user: it
	// lists and drops partitions and cannot read events. It carries the
	// password, so none of these DSNs may be logged or put in an error.
	ClickHousePruneDSN string
}

func loadPruneConfig() (pruneConfig, error) {
	cfg := pruneConfig{
		DatabaseURL:        os.Getenv("AUDIT_ADMIN_DATABASE_URL"),
		ClickHouseDSN:      os.Getenv("AUDIT_CLICKHOUSE_DSN"),
		ClickHousePruneDSN: os.Getenv("AUDIT_CLICKHOUSE_PRUNE_DSN"),
	}
	if err := requireEnv(
		envVar{"AUDIT_ADMIN_DATABASE_URL", cfg.DatabaseURL},
		envVar{"AUDIT_CLICKHOUSE_DSN", cfg.ClickHouseDSN},
		envVar{"AUDIT_CLICKHOUSE_PRUNE_DSN", cfg.ClickHousePruneDSN},
	); err != nil {
		return pruneConfig{}, err
	}
	return cfg, nil
}

// pruneRunner is the pruning pass. *audit.Pruner satisfies it.
type pruneRunner interface {
	Prune(ctx context.Context) (audit.PruneResult, error)
}

// pruneOnce runs one pass and logs what it did. A held partition is logged at
// warn with its project and reason: a stalled archive is the condition an alert
// on this log line watches (audit-log-design.md 4.3節).
func pruneOnce(ctx context.Context, logger *slog.Logger, runner pruneRunner) error {
	res, err := runner.Prune(ctx)
	for _, part := range res.Dropped {
		logger.InfoContext(ctx, "audit-admin prune: partition dropped", "retention_class", part.RetentionClass, "month", part.Month)
	}
	var maxLag time.Duration
	for _, held := range res.Held {
		maxLag = max(maxLag, held.WatermarkLag)
		logger.WarnContext(ctx, "audit-admin prune: expired partition held back",
			"retention_class", held.Partition.RetentionClass, "month", held.Partition.Month,
			"project_id", held.ProjectID, "reason", held.Reason,
			"watermark_lag_seconds", int64(held.WatermarkLag.Seconds()))
	}
	logger.InfoContext(ctx, "audit-admin prune: finished", "dropped", len(res.Dropped), "held", len(res.Held), "not_expired", res.NotExpired,
		"max_watermark_lag_seconds", int64(maxLag.Seconds()))
	return err
}

// runPrune is the `audit-admin prune` Job. Like migrate and archive it stays
// away from observability.Init: it is a short-lived Job whose errors are
// returned to main.
func runPrune(ctx context.Context, logger *slog.Logger, cfg pruneConfig) error {
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, pruneMaxConns, "audit-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	readConn, err := auditch.Open(ctx, cfg.ClickHouseDSN, nil)
	if err != nil {
		return fmt.Errorf("connect clickhouse: %w", err)
	}
	defer func() { _ = readConn.Close() }()
	pruneConn, err := auditch.Open(ctx, cfg.ClickHousePruneDSN, nil)
	if err != nil {
		return fmt.Errorf("connect clickhouse as the pruning user: %w", err)
	}
	defer func() { _ = pruneConn.Close() }()

	pruner := audit.NewPruner(
		auditchrepo.NewPartitionRepository(readConn, pruneConn),
		auditrepo.NewRetentionPolicyRepository(pool),
		auditrepo.NewArchiveRunRepository(pool),
		audit.PrunerConfig{},
	)
	return pruneOnce(ctx, logger, pruner)
}
