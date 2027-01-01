package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/metering"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs them all on one
	// host).
	defaultHTTPAddr                = ":8123"
	defaultServiceOperatorHTTPAddr = ":8124"

	// defaultDatabaseMaxConns is an explicit ceiling rather than pgxpool's default, which scales
	// with CPU count and would let replicas exhaust Postgres' connection slots. The leader lock
	// holds one more connection on top (see main.go).
	defaultDatabaseMaxConns = 5

	// defaultBackfillHorizon is how far back each tick looks for unfinished hours: the minimum
	// Prometheus retention (metering.DefaultMinRetention), the furthest a collection can be
	// recovered from anyway. Finished hours are skipped, so this costs nothing in steady state.
	defaultBackfillHorizon = metering.DefaultMinRetention

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Metering Service is registered under as a
	// trusted system service (scripts/dev-bootstrap.sh).
	defaultAuditSourceService = "metering"
)

// config holds cmd/metering-admin's env-derived wiring.
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only IAM and Operators
	// should reach it, so this listener must never sit behind the public Traefik entrypoint
	// HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// DatabaseURL is Metering Service's own Postgres (db/metering).
	DatabaseURL      string
	DatabaseMaxConns int32

	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address (project-admin's
	// internal listener), used to resolve a Project's Organization.
	ProjectPlatformAdminAddr string

	// OrganizationPlatformAdminAddr is OrganizationPlatformAdminService's address. It decides
	// whether a caller owns an Organization for GetOrganizationProjectUsage; empty turns that
	// RPC off (Unimplemented).
	OrganizationPlatformAdminAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Metering Service as its own
	// trusted ServiceAccount (Client Credentials Grant). Its registered service_name must be
	// "metering": the usage sources let that caller alone in.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit recording off.
	// AuditSourceService is the source_service sent, compared exactly by the writer with the
	// registered service_name.
	AuditWriterAddr    string
	AuditSourceService string

	// SourceAddrs maps a usage source (metering.Sources) to the address of its
	// UsageSourceService. A source without an address is not collected.
	SourceAddrs map[string]string

	// TickInterval is how often the leader runs a collection tick; it is also the snapshot
	// sampling period.
	TickInterval time.Duration
	// Horizon is how far back a tick looks for unfinished hours (the backfill).
	Horizon time.Duration
	// LateWindow is how long after an hour ends it may still be rewritten.
	LateWindow time.Duration

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                      envOr("METERING_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:       envOr("METERING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		DatabaseURL:                   getenv("METERING_ADMIN_DATABASE_URL"),
		ProjectPlatformAdminAddr:      getenv("METERING_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		OrganizationPlatformAdminAddr: getenv("METERING_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:                 getenv("METERING_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:                 getenv("METERING_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:             getenv("METERING_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath:      envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:             envOr("METERING_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:               getenv("METERING_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:            envOr("METERING_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		SourceAddrs:                   map[string]string{},
	}

	var missing []string
	for _, name := range []string{
		"METERING_ADMIN_DATABASE_URL", "METERING_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR",
		"METERING_ADMIN_HYDRA_TOKEN_URL", "METERING_ADMIN_HYDRA_CLIENT_ID", "METERING_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("metering-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	// The writer refuses every event whose source_service is not a lowercase service name and the
	// sender resends refused batches, so a bad name would only surface as a growing queue. Fail
	// at startup, but only when audit is on.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("metering-admin: METERING_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	for _, source := range metering.Sources() {
		if addr := getenv(sourceAddrEnv(source.Name)); addr != "" {
			cfg.SourceAddrs[source.Name] = addr
		}
	}

	maxConns, err := envPositiveInt(getenv, "METERING_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, err
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	for _, d := range []struct {
		env string
		def time.Duration
		dst *time.Duration
	}{
		{"METERING_ADMIN_TICK_INTERVAL", metering.SamplePeriod, &cfg.TickInterval},
		{"METERING_ADMIN_BACKFILL_HORIZON", defaultBackfillHorizon, &cfg.Horizon},
		{"METERING_ADMIN_LATE_WINDOW", metering.DefaultLateWindow, &cfg.LateWindow},
		{"METERING_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout, &cfg.ShutdownTimeout},
	} {
		v, err := envPositiveDuration(getenv, d.env, d.def)
		if err != nil {
			return config{}, err
		}
		*d.dst = v
	}
	return cfg, nil
}

// sourceAddrEnv names the variable holding a source's UsageSourceService address.
func sourceAddrEnv(source string) string {
	return "METERING_ADMIN_" + strings.ToUpper(source) + "_USAGE_ADDR"
}

func envPositiveInt(getenv func(string) string, env string, def int) (int, error) {
	raw := strings.TrimSpace(getenv(env))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("metering-admin: invalid %s %q: must be a positive integer", env, raw)
	}
	return n, nil
}

func envPositiveDuration(getenv func(string) string, env string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(env))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("metering-admin: invalid %s %q: must be a positive duration such as 10m", env, raw)
	}
	return d, nil
}
