package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	defaultGRPCAddr    = ":9096"
	defaultMetricsAddr = ":8087"

	// defaultInsertQuorum is 1 for single-replica deployments (local dev and
	// the small-scale layout); production Helm values set 2 for the 1 shard x
	// 2 replicas layout (audit-log-design.md 7章). ClickHouse fails an insert
	// whose quorum exceeds the live replicas (TOO_FEW_LIVE_REPLICAS).
	defaultInsertQuorum = 1

	// defaultGRPCMaxConnectionAge makes the server close each connection after
	// this long (plus jitter), which is what makes clients re-resolve the
	// writer's DNS name and follow scale-out/scale-in: grpc-go otherwise only
	// re-resolves when a connection is lost (ADR-0048「実装着手前の検証項目」).
	defaultGRPCMaxConnectionAge = 5 * time.Minute

	// defaultShutdownTimeout bounds how long shutdown waits for in-flight
	// ingest calls (and their batches) to finish before forcing the server down.
	// Together with observabilityFlushTimeout (main.go) it must fit the pod's
	// terminationGracePeriodSeconds (Kubernetes default 30s): a SIGKILL during
	// the drain would drop unflushed batches, i.e. audit data. Raise the grace
	// period in the Helm values before raising this.
	defaultShutdownTimeout = 20 * time.Second

	// The batch defaults come from the Phase 2 benchmark: 1,000+ events per
	// insert reach the 10k events/s target, 100 do not (audit-log-design.md 6章).
	defaultMaxBatchEvents      = 5000
	defaultBatchMaxWait        = 50 * time.Millisecond
	defaultMaxEventsPerRequest = 1000

	// The rate limit is provisional: it is to be fixed after the Phase 2
	// benchmark of a multi-writer deployment (audit-log-design.md 6章). The
	// burst must cover a whole request, or a full request could never be admitted.
	defaultRateLimitEventsPerSecond = 5000
	defaultRateLimitBurst           = 10000

	// defaultInternalProjectID is the seeded internal Project (ADR-0025,
	// db/project/migrations/000003_seed_internal_project), the scope of
	// platform events. Its events are pinned to the longest retention class
	// (audit-log-design.md 4.3節).
	defaultInternalProjectID = "00000000-0000-0000-0000-000000000000"

	// defaultJWTAudience is the ingest-only audience (ADR-0050 Decision 5). It is
	// deliberately not the gateway's "minerva-gateway": a token minted for the
	// tenant-facing API must not be accepted by the writer.
	defaultJWTAudience = "minerva-audit-ingest"
)

// config holds cmd/audit-writer's env-derived wiring.
type config struct {
	// ClickHouseDSN (AUDIT_CLICKHOUSE_DSN) is the runtime user's DSN: INSERT and
	// SELECT on audit.audit_events only (audit-log-design.md 4.4節). It carries
	// the password, so it must never be logged or put in an error.
	ClickHouseDSN string

	// DatabaseURL (AUDIT_WRITER_DATABASE_URL) is the Postgres metadata database
	// the writer reads retention policies from (4.2節). It needs SELECT on
	// audit_retention_policies only. It carries the password: never log it.
	DatabaseURL string

	// JWKSURL (AUDIT_WRITER_JWKS_URL), JWTIssuer (AUDIT_WRITER_JWT_ISSUER) and
	// JWTAudience (AUDIT_WRITER_JWT_AUDIENCE) configure the local verification of
	// the senders' access tokens (ADR-0050). The writer never asks IAM whether a
	// token is good, so an IAM outage cannot stop ingest.
	JWKSURL     string
	JWTIssuer   string
	JWTAudience string

	GRPCAddr    string
	MetricsAddr string

	// InsertQuorum (AUDIT_WRITER_INSERT_QUORUM) is the insert_quorum every
	// insert on the writer's ClickHouse connection is sent with.
	InsertQuorum int

	GRPCMaxConnectionAge time.Duration
	ShutdownTimeout      time.Duration

	// MaxBatchEvents and BatchMaxWait tune the group commit: a batch is flushed
	// at that many events or after that wait, whichever comes first.
	MaxBatchEvents int
	BatchMaxWait   time.Duration

	// MaxEventsPerRequest caps one RecordEvents call.
	MaxEventsPerRequest int

	// RateLimitEventsPerSecond and RateLimitBurst are the per-source_service
	// ingest limit.
	RateLimitEventsPerSecond int
	RateLimitBurst           int

	// InternalProjectID is the Project whose events are pinned to 365d.
	InternalProjectID string

	// PprofEnabled mounts /debug/pprof/ on the metrics HTTP mux when true
	// (2026-09-26 perf-testing decision, mirroring cmd/iam-authz). Off by
	// default since it reveals runtime internals; opt in only for a local
	// load-test session.
	PprofEnabled bool
}

func loadConfig() (config, error) {
	cfg := config{
		ClickHouseDSN:     os.Getenv("AUDIT_CLICKHOUSE_DSN"),
		DatabaseURL:       os.Getenv("AUDIT_WRITER_DATABASE_URL"),
		JWKSURL:           os.Getenv("AUDIT_WRITER_JWKS_URL"),
		JWTIssuer:         os.Getenv("AUDIT_WRITER_JWT_ISSUER"),
		JWTAudience:       envOrDefault("AUDIT_WRITER_JWT_AUDIENCE", defaultJWTAudience),
		GRPCAddr:          envOrDefault("AUDIT_WRITER_GRPC_ADDR", defaultGRPCAddr),
		MetricsAddr:       envOrDefault("AUDIT_WRITER_METRICS_ADDR", defaultMetricsAddr),
		InternalProjectID: envOrDefault("AUDIT_WRITER_INTERNAL_PROJECT_ID", defaultInternalProjectID),
	}
	if cfg.ClickHouseDSN == "" {
		return config{}, errors.New("audit-writer: missing required env var AUDIT_CLICKHOUSE_DSN")
	}
	if cfg.DatabaseURL == "" {
		return config{}, errors.New("audit-writer: missing required env var AUDIT_WRITER_DATABASE_URL")
	}
	if cfg.JWKSURL == "" {
		return config{}, errors.New("audit-writer: missing required env var AUDIT_WRITER_JWKS_URL")
	}
	if cfg.JWTIssuer == "" {
		return config{}, errors.New("audit-writer: missing required env var AUDIT_WRITER_JWT_ISSUER")
	}
	// tokenverify skips the audience check for an empty audience, which would let
	// a tenant-facing token through, so a blank value is refused rather than
	// silently trimmed into "no check".
	if strings.TrimSpace(cfg.JWTAudience) == "" {
		return config{}, errors.New("audit-writer: AUDIT_WRITER_JWT_AUDIENCE must not be blank")
	}

	ints := []struct {
		key string
		def int
		dst *int
	}{
		{"AUDIT_WRITER_INSERT_QUORUM", defaultInsertQuorum, &cfg.InsertQuorum},
		{"AUDIT_WRITER_MAX_BATCH_EVENTS", defaultMaxBatchEvents, &cfg.MaxBatchEvents},
		{"AUDIT_WRITER_MAX_EVENTS_PER_REQUEST", defaultMaxEventsPerRequest, &cfg.MaxEventsPerRequest},
		{"AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND", defaultRateLimitEventsPerSecond, &cfg.RateLimitEventsPerSecond},
		{"AUDIT_WRITER_RATE_LIMIT_BURST", defaultRateLimitBurst, &cfg.RateLimitBurst},
	}
	for _, f := range ints {
		v, err := envPositiveInt(f.key, f.def)
		if err != nil {
			return config{}, fmt.Errorf("audit-writer: %w", err)
		}
		*f.dst = v
	}
	durations := []struct {
		key string
		def time.Duration
		dst *time.Duration
	}{
		{"AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE", defaultGRPCMaxConnectionAge, &cfg.GRPCMaxConnectionAge},
		{"AUDIT_WRITER_SHUTDOWN_TIMEOUT", defaultShutdownTimeout, &cfg.ShutdownTimeout},
		{"AUDIT_WRITER_BATCH_MAX_WAIT", defaultBatchMaxWait, &cfg.BatchMaxWait},
	}
	for _, f := range durations {
		v, err := envPositiveDuration(f.key, f.def)
		if err != nil {
			return config{}, fmt.Errorf("audit-writer: %w", err)
		}
		*f.dst = v
	}

	if cfg.RateLimitBurst < cfg.MaxEventsPerRequest {
		return config{}, fmt.Errorf("audit-writer: AUDIT_WRITER_RATE_LIMIT_BURST (%d) must be at least AUDIT_WRITER_MAX_EVENTS_PER_REQUEST (%d): a full request could never be admitted",
			cfg.RateLimitBurst, cfg.MaxEventsPerRequest)
	}

	pprofEnabled, err := envconfig.Bool("AUDIT_WRITER_PPROF_ENABLED", false)
	if err != nil {
		return config{}, fmt.Errorf("audit-writer: %w", err)
	}
	cfg.PprofEnabled = pprofEnabled

	return cfg, nil
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}

func envPositiveInt(key string, def int) (int, error) {
	return envconfig.PositiveInt(key, def)
}

func envPositiveDuration(key string, def time.Duration) (time.Duration, error) {
	return envconfig.PositiveDuration(key, def)
}
