// Command audit-writer is the Audit Log Service's ingest process
// (audit-log-design.md 2章, ADR-0048): it serves AuditIngestService over gRPC
// and batch-inserts the accepted events into ClickHouse. It is split from
// audit-admin (the query API) so ingest load scales independently of queries.
//
// It wires configuration, observability, the ClickHouse connection, the
// Postgres policy store and graceful shutdown around services/audit's ingest
// handler (validation, retention class, group commit, rate limit; Phase 3).
// Every call is authenticated first: the sender must present a token for the
// ingest-only audience that names a trusted system service, and may only record
// events under that service's own name (ADR-0050).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/db/auditch"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/grpcserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/audit"
)

const (
	// metricsReadHeaderTimeout guards the metrics listener against slow-header
	// clients.
	metricsReadHeaderTimeout = 5 * time.Second

	// observabilityFlushTimeout bounds the final trace/metric flush, which runs
	// after the drain, so the whole shutdown stays within
	// ShutdownTimeout + observabilityFlushTimeout.
	observabilityFlushTimeout = 5 * time.Second
)

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("audit-writer: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	// A failed first fetch of the signing keys does not stop the writer, and so
	// does not surface as an error here (pkg/tokenverify tolerates a Hydra outage
	// at startup): a mistyped AUDIT_WRITER_JWKS_URL also starts a writer, which
	// then refuses every call Unauthenticated (fail closed, ADR-0050) and shows
	// up as the minerva.audit.ingest.auth.rejected{reason=invalid_token} counter.
	// Once Hydra is reachable the keys are picked up on the next refresh, which
	// can take minutes (unknown-kid refreshes are rate-limited); senders retry
	// those refusals meanwhile.
	//
	// The refresh goroutine outlives the drain (WithoutCancel, so a key rotated
	// while draining still verifies) and stops when run returns.
	keysCtx, stopKeys := context.WithCancel(context.WithoutCancel(ctx))
	defer stopKeys()
	verifier, err := tokenverify.NewJWKSVerifier(keysCtx, cfg.JWKSURL, cfg.JWTIssuer, cfg.JWTAudience)
	if err != nil {
		return fmt.Errorf("audit-writer: load ingest token verification keys: %w", err)
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "audit-writer",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// Every insert on this connection carries insert_quorum (audit-log-design.md
	// 7章).
	conn, err := auditch.Open(ctx, cfg.ClickHouseDSN, clickhouse.Settings{"insert_quorum": cfg.InsertQuorum})
	if err != nil {
		return fmt.Errorf("connect clickhouse: %w", err)
	}
	defer func() { _ = conn.Close() }()
	logger.InfoContext(ctx, "audit-writer: clickhouse connected", "insert_quorum", cfg.InsertQuorum)

	// pgxpool connects lazily: an unreachable Postgres must not stop the writer
	// from starting or recording, because retention_class falls back to the
	// default while the policy store is down (audit-log-design.md 4.2節).
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, 0, "audit-writer")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	// One set of instruments for the ingest handler and the auth interceptor.
	// Created after observability.Init, whose MeterProvider they bind to.
	metrics := audit.NewOTelMetrics(otel.Meter(audit.OTelMeterName))

	// Deferred after the connections so it runs first on return: the batcher
	// must stop before the ClickHouse connection it writes to is closed.
	ingest, closeIngest := newIngest(cfg, conn, pool, metrics, logger)
	defer closeIngest()

	// "tcp4" for the same WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	grpcListener, err := net.Listen("tcp4", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.GRPCAddr, err)
	}
	metricsListener, err := net.Listen("tcp4", cfg.MetricsAddr)
	if err != nil {
		_ = grpcListener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.MetricsAddr, err)
	}
	metricsServer := &http.Server{
		Handler:           newMetricsMux(cfg.PprofEnabled),
		ReadHeaderTimeout: metricsReadHeaderTimeout,
	}
	go func() {
		if err := metricsServer.Serve(metricsListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.ErrorContext(ctx, "audit-writer: metrics server error", "error", err)
		}
	}()
	defer func() { _ = metricsServer.Close() }()

	logger.InfoContext(ctx, "audit-writer: ingest gRPC listening", "addr", cfg.GRPCAddr, "metrics_addr", cfg.MetricsAddr)
	auth := audit.NewIngestAuthInterceptor(verifier, metrics, logger)
	return grpcserve.Serve(ctx, newGRPCServer(cfg, ingest, auth), grpcListener, cfg.ShutdownTimeout)
}
