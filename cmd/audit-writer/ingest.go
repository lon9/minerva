package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/services/audit"
)

const (
	// internalProjectRetentionClass pins the internal Project's events to the
	// longest class: platform events cannot be archived to a tenant bucket, so
	// they must outlive the tenant default (audit-log-design.md 4.3節).
	internalProjectRetentionClass = "365d"

	// batcherCloseTimeout bounds how long closing the batcher waits for retries
	// to give up. The gRPC drain has already waited for every in-flight call by
	// then, so this only matters after a forced stop.
	batcherCloseTimeout = 5 * time.Second
)

// newIngest assembles services/audit's ingest handler from the writer's
// connections. The returned close function stops the batcher; call it before
// closing the connections. metrics is shared with the auth interceptor, so both
// report through one set of instruments.
func newIngest(cfg config, conn driver.Conn, pool *pgxpool.Pool, metrics audit.Metrics, logger *slog.Logger) (*audit.IngestServer, func()) {
	batcher := audit.NewBatcher(auditchrepo.NewEventRepository(conn), metrics, audit.BatcherConfig{
		MaxBatchEvents: cfg.MaxBatchEvents,
		MaxWait:        cfg.BatchMaxWait,
		Logger:         logger,
	})
	retention := audit.NewRetentionResolver(auditrepo.NewRetentionPolicyRepository(pool), metrics, audit.RetentionConfig{
		Pinned: map[string]string{cfg.InternalProjectID: internalProjectRetentionClass},
	})
	limiter := audit.NewRateLimiter(audit.RateLimitConfig{
		EventsPerSecond: float64(cfg.RateLimitEventsPerSecond),
		Burst:           cfg.RateLimitBurst,
	})
	server := audit.NewIngestServer(audit.IngestDeps{
		Submitter:           batcher,
		Retention:           retention,
		Limiter:             limiter,
		Metrics:             metrics,
		Logger:              logger,
		MaxEventsPerRequest: cfg.MaxEventsPerRequest,
	})

	closeIngest := func() {
		ctx, cancel := context.WithTimeout(context.Background(), batcherCloseTimeout)
		defer cancel()
		if err := batcher.Close(ctx); err != nil {
			logger.Error("audit-writer: batcher did not drain before its close timeout", "error", err)
		}
	}
	return server, closeIngest
}
