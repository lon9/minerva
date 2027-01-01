package main

import (
	"fmt"
	"os"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	// defaultDatabaseMaxConns is an explicit ceiling on the metadata pool
	// (retention policies and archive runs: low-frequency reads/writes), rather
	// than pgxpool's CPU-scaled default (2026-09-09 resource-minimization
	// decision, same as cmd/project-admin).
	defaultDatabaseMaxConns = 5

	// defaultHTTPAddr must stay distinct from the other cmd/ processes' ports
	// (:8080-:8085, :8087, :9095-:9096) since local dev runs them on one host.
	defaultHTTPAddr = ":8086"

	// defaultPlatformHTTPAddr serves AuditPlatformAdminService (Operator-only, 3.4節)
	// on its own listener, the same "second internal-only listener" shape as
	// cmd/iam-admin's IAM_ADMIN_PLATFORM_HTTP_ADDR. It must stay off the public
	// Traefik entrypoint; deploy/helm/traefik/dynamic/audit-platform-routers.yml routes to it
	// on the internal entrypoint only.
	defaultPlatformHTTPAddr = ":8088"

	// defaultShutdownTimeout bounds how long shutdown waits for in-flight
	// requests. Together with observabilityFlushTimeout (main.go) it must fit
	// the pod's terminationGracePeriodSeconds (Kubernetes default 30s); raise
	// the grace period in the Helm values before raising this.
	defaultShutdownTimeout = 20 * time.Second

	// defaultInternalProjectID is the seeded internal Project (ADR-0025), the
	// same default as cmd/audit-writer. Its events are served only by
	// AuditPlatformAdminService, so the tenant AuditService refuses this project.
	defaultInternalProjectID = "00000000-0000-0000-0000-000000000000"

	// defaultAuditSourceService is the service_name the Operator registers the
	// Audit Log Service under (scripts/dev-bootstrap.sh --service-name=audit).
	defaultAuditSourceService = "audit"
)

// config holds cmd/audit-admin's env-derived wiring.
type config struct {
	// DatabaseURL (AUDIT_ADMIN_DATABASE_URL) is the Postgres metadata database
	// (retention policies, archive runs, ClickHouse migration state).
	DatabaseURL      string
	DatabaseMaxConns int32

	HTTPAddr        string
	ShutdownTimeout time.Duration

	// PlatformHTTPAddr (AUDIT_ADMIN_PLATFORM_HTTP_ADDR) is the listener for
	// AuditPlatformAdminService only. It has no CheckPermission guard: its sole
	// protection is that it is reachable only through the internal entrypoint's
	// ForwardAuth chain, plus the is_operator claim check (ADR-0023, ADR-0049).
	PlatformHTTPAddr string

	// ClickHouseDSN (AUDIT_CLICKHOUSE_DSN) is the runtime user's DSN: INSERT and
	// SELECT on audit.audit_events only (audit-log-design.md 4.4節). It carries
	// the password, like DatabaseURL: neither may be logged or put in an error.
	ClickHouseDSN string

	// AuthzNodeAgentSocketPath/AuthzFallbackAddr configure pkg/authz.Dial, used
	// by Phase 4's CheckPermission guard. The socket path env var is
	// deliberately not AUDIT_ADMIN-prefixed: it names a node-local resource
	// shared by every pkg/authz.Dial caller on the node.
	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// InternalProjectID (AUDIT_ADMIN_INTERNAL_PROJECT_ID) is the platform-scope
	// Project. It must match audit-writer's AUDIT_WRITER_INTERNAL_PROJECT_ID.
	InternalProjectID string

	// AuditWriterAddr (AUDIT_ADMIN_AUDIT_WRITER_ADDR) is audit-writer's gRPC
	// address, where audit-admin sends the events of its own operations (a
	// retention policy change). Empty turns that recording off. It authenticates
	// with the AUDIT_ADMIN_HYDRA_* client (the audit-log-service ServiceAccount),
	// which is therefore required whenever this is set.
	AuditWriterAddr string
	// AuditSourceService (AUDIT_ADMIN_AUDIT_SOURCE_SERVICE) is the source_service
	// sent. The writer compares it with the service_name the Operator registered
	// the ServiceAccount under, exactly.
	AuditSourceService string

	// Archive configures the calls to IAM and Storage that verify an archive
	// bucket when archive is turned on. Left unset, turning archive on is
	// refused (services/audit.QueryDeps.Buckets nil).
	Archive archiveConfig

	// ArchivePublicKeysFile (AUDIT_ADMIN_ARCHIVE_PUBLIC_KEYS_FILE) is a PEM bundle
	// of the public keys that verify archive manifests: the current one and any
	// retired ones. It is not secret (a ConfigMap will do) and is served by
	// GetArchiveSigningKeys. Unset in a deployment that does not archive.
	ArchivePublicKeysFile string
}

// archiveConfig is the optional wiring that lets audit-admin ask Storage, as
// the Audit Log Service's own trusted ServiceAccount, whether an archive bucket
// exists (audit-log-design.md 4.5節). It is all-or-nothing: StorageAddr turns it
// on and the rest are then required. HydraClientSecret may not be logged or put
// in an error.
type archiveConfig struct {
	// StorageAddr (AUDIT_ADMIN_STORAGE_ADDR) is where StorageService is
	// reachable by an authenticated internal caller (behind Traefik, which
	// resolves the caller; storage-admin does not verify tokens itself).
	StorageAddr string
	// IAMPlatformAdminAddr (AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR) serves the
	// self-grant of storage.buckets.read.
	IAMPlatformAdminAddr string
	// HydraTokenURL/HydraClientID/HydraClientSecret (AUDIT_ADMIN_HYDRA_*) are
	// the audit-log-service trusted ServiceAccount's Client Credentials.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string
}

// Enabled reports whether bucket verification is configured.
func (a archiveConfig) Enabled() bool { return a.StorageAddr != "" }

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL:              os.Getenv("AUDIT_ADMIN_DATABASE_URL"),
		HTTPAddr:                 envOrDefault("AUDIT_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		PlatformHTTPAddr:         envOrDefault("AUDIT_ADMIN_PLATFORM_HTTP_ADDR", defaultPlatformHTTPAddr),
		ClickHouseDSN:            os.Getenv("AUDIT_CLICKHOUSE_DSN"),
		AuthzNodeAgentSocketPath: envOrDefault("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOrDefault("AUDIT_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		InternalProjectID:        envOrDefault("AUDIT_ADMIN_INTERNAL_PROJECT_ID", defaultInternalProjectID),
		ArchivePublicKeysFile:    os.Getenv("AUDIT_ADMIN_ARCHIVE_PUBLIC_KEYS_FILE"),
		AuditWriterAddr:          os.Getenv("AUDIT_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOrDefault("AUDIT_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		Archive: archiveConfig{
			StorageAddr:          os.Getenv("AUDIT_ADMIN_STORAGE_ADDR"),
			IAMPlatformAdminAddr: os.Getenv("AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
			HydraTokenURL:        os.Getenv("AUDIT_ADMIN_HYDRA_TOKEN_URL"),
			HydraClientID:        os.Getenv("AUDIT_ADMIN_HYDRA_CLIENT_ID"),
			HydraClientSecret:    os.Getenv("AUDIT_ADMIN_HYDRA_CLIENT_SECRET"),
		},
	}
	if err := requireEnv(
		envVar{"AUDIT_ADMIN_DATABASE_URL", cfg.DatabaseURL},
		envVar{"AUDIT_CLICKHOUSE_DSN", cfg.ClickHouseDSN},
	); err != nil {
		return config{}, err
	}

	if cfg.Archive.Enabled() {
		if err := requireEnv(
			envVar{"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR", cfg.Archive.IAMPlatformAdminAddr},
			envVar{"AUDIT_ADMIN_HYDRA_TOKEN_URL", cfg.Archive.HydraTokenURL},
			envVar{"AUDIT_ADMIN_HYDRA_CLIENT_ID", cfg.Archive.HydraClientID},
			envVar{"AUDIT_ADMIN_HYDRA_CLIENT_SECRET", cfg.Archive.HydraClientSecret},
		); err != nil {
			return config{}, fmt.Errorf("%w (required because AUDIT_ADMIN_STORAGE_ADDR is set)", err)
		}
	}

	if cfg.AuditWriterAddr != "" {
		if err := requireEnv(
			envVar{"AUDIT_ADMIN_HYDRA_TOKEN_URL", cfg.Archive.HydraTokenURL},
			envVar{"AUDIT_ADMIN_HYDRA_CLIENT_ID", cfg.Archive.HydraClientID},
			envVar{"AUDIT_ADMIN_HYDRA_CLIENT_SECRET", cfg.Archive.HydraClientSecret},
		); err != nil {
			return config{}, fmt.Errorf("%w (required because AUDIT_ADMIN_AUDIT_WRITER_ADDR is set)", err)
		}
		// The writer refuses every event whose source_service is not a lowercase
		// service name and the sender resends refused batches, so a bad name would
		// only surface as a growing queue. Fail at startup.
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("audit-admin: AUDIT_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
		}
	}

	maxConns, err := envPositiveInt("AUDIT_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("audit-admin: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	if cfg.ShutdownTimeout, err = envPositiveDuration("AUDIT_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, fmt.Errorf("audit-admin: %w", err)
	}
	return cfg, nil
}

// migrateConfig is the `audit-admin migrate` Job's wiring. It is deliberately
// separate from config: the Job holds the DDL credential and nothing else, so
// it must not need the runtime DSN, the authz endpoint, or an HTTP address.
type migrateConfig struct {
	// DatabaseURL (AUDIT_ADMIN_DATABASE_URL) is the Postgres metadata database:
	// db/audit's own schema, plus the ClickHouse migration state and lock.
	DatabaseURL string

	// ClickHouseMigrateDSN (AUDIT_CLICKHOUSE_MIGRATE_DSN) is the migration
	// user's DSN (DDL only, audit-log-design.md 4.4節). It names no database:
	// the `audit` database is created by the first migration. It carries the
	// password, so it may not be logged or put in an error.
	ClickHouseMigrateDSN string
}

func loadMigrateConfig() (migrateConfig, error) {
	cfg := migrateConfig{
		DatabaseURL:          os.Getenv("AUDIT_ADMIN_DATABASE_URL"),
		ClickHouseMigrateDSN: os.Getenv("AUDIT_CLICKHOUSE_MIGRATE_DSN"),
	}
	if err := requireEnv(
		envVar{"AUDIT_ADMIN_DATABASE_URL", cfg.DatabaseURL},
		envVar{"AUDIT_CLICKHOUSE_MIGRATE_DSN", cfg.ClickHouseMigrateDSN},
	); err != nil {
		return migrateConfig{}, err
	}
	return cfg, nil
}

// envVar is a required environment variable and the value read for it.
type envVar struct{ name, value string }

// requireEnv fails naming the first of vars whose value is empty.
func requireEnv(vars ...envVar) error {
	for _, v := range vars {
		if v.value == "" {
			return fmt.Errorf("audit-admin: missing required env var %s", v.name)
		}
	}
	return nil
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
