package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/notification"
)

const (
	defaultDatabaseMaxConns        = 5
	defaultGRPCAddr                = ":9097"
	defaultMetricsAddr             = ":8090"
	defaultServiceOperatorHTTPAddr = ":8092"

	// defaultJWTAudience is the ingest-only audience (mirrors ADR-0050
	// Decision 5 for the Audit Log Service). It must stay equal to
	// pkg/platformevents.IngestAudience: a token minted for the gateway's
	// tenant-facing audience must not be accepted here.
	defaultJWTAudience = "minerva-notification-ingest"

	// defaultGRPCMaxConnectionAge makes the server close each connection after
	// this long (plus jitter), which is what makes clients re-resolve the
	// worker's DNS name and follow scale-out/scale-in: grpc-go otherwise only
	// re-resolves when a connection is lost (same reasoning as cmd/audit-writer,
	// ADR-0048「実装着手前の検証項目」).
	defaultGRPCMaxConnectionAge = 5 * time.Minute

	// defaultShutdownTimeout bounds how long shutdown waits for in-flight
	// ingest calls to finish before forcing the server down. Together with
	// observabilityFlushTimeout (main.go) it must fit the pod's
	// terminationGracePeriodSeconds (Kubernetes default 30s).
	defaultShutdownTimeout = 20 * time.Second
)

// config holds cmd/notification-worker's env-derived wiring.
type config struct {
	// DatabaseURL (NOTIFICATION_WORKER_DATABASE_URL) is Notification Service's
	// Postgres database (db/notification's schema), the same database
	// notification-admin serves reads from. The worker connects to it but does
	// not migrate it (notification-admin owns the schema).
	DatabaseURL      string
	DatabaseMaxConns int32

	// JWKSURL (NOTIFICATION_WORKER_JWKS_URL), JWTIssuer (NOTIFICATION_WORKER_JWT_ISSUER)
	// and JWTAudience (NOTIFICATION_WORKER_JWT_AUDIENCE) configure the local
	// verification of senders' access tokens (ADR-0050, reused). The worker
	// never asks IAM whether a token is good, so an IAM outage cannot stop
	// ingest.
	JWKSURL     string
	JWTIssuer   string
	JWTAudience string

	GRPCAddr    string
	MetricsAddr string

	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029/
	// ADR-0030): only OnProjectServiceEnabled, called by Project Service's
	// CreateProject to self-grant notification-worker's trusted
	// ServiceAccount the "iam.security.reviewer" RoleBinding on every new
	// project. Always listened on (unlike IAMPlatformAdminAddr, this is not
	// opt-in): a worker not yet configured with IAM credentials still
	// accepts the call and fails it explicitly (errFanoutNotConfigured)
	// rather than refusing the connection outright, mirrors
	// cmd/project-admin's identically-shaped ServiceOperatorHTTPAddr. Its
	// default port must stay distinct from GRPCAddr/MetricsAddr above.
	ServiceOperatorHTTPAddr string

	GRPCMaxConnectionAge time.Duration
	ShutdownTimeout      time.Duration

	// IAMPlatformAdminAddr is IamPlatformAdminService's address (mirrors
	// cmd/project-admin's IAMPlatformAdminAddr): in production this is
	// Traefik's internal-only entryPoint, never IAM Admin's public
	// IamAdminService port directly. ListOperators and
	// GrantRoleToServiceGroup (called from
	// services/notification.ServiceOperatorServer, not from this fan-out
	// path) live there.
	IAMPlatformAdminAddr string

	// IAMAdminAddr is the tenant-facing IamAdminService's address - Traefik's
	// public "web" entryPoint, the same gateway route any ordinary caller
	// reaches. ListRoleBindings/ListGroupMembers (design doc 4章's PROJECT
	// scope fan-out) call this, not IamPlatformAdminService: since Project
	// Service's CreateProject now grants notification-worker's own trusted
	// ServiceAccount the "iam.security.reviewer" RoleBinding on every project
	// at creation time (IamPlatformAdminService.GrantRoleToServiceGroup,
	// called from OnProjectServiceEnabled), these tenant RPCs' normal
	// requirePermission guard is satisfied like any other RoleBinding holder
	// - the former IamPlatformAdminService.ListRoleBindings/ListGroupMembers
	// bypass RPCs no longer exist.
	IAMAdminAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate
	// notification-worker's own outbound calls (ListRoleBindings/
	// ListGroupMembers/ListOperators) via Hydra's Client Credentials Grant,
	// same pattern as cmd/project-admin's identically-named fields - the
	// resulting token's principal must be registered in IAM's
	// trusted_system_services (ADR-0025) for requireTrustedSystemService to
	// pass.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// AuthzNodeAgentSocketPath/AuthzFallbackAddr configure
	// RecipientResolver's PROJECT-scope CheckPermission calls
	// (pkg/authz.Client): dialed against the local Node Agent's UDS first,
	// falling back to IAM Authz directly if that socket is unreachable
	// (design doc 6.6), the same path every other pkg/authz.Dial caller
	// uses. The socket path env var is intentionally not
	// NOTIFICATION_WORKER-prefixed, for the same reason cmd/project-admin's
	// isn't: it names a node-local resource shared by every pkg/authz.Dial
	// caller on the same node.
	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// SecretEncryptionKeys (NOTIFICATION_WORKER_SECRET_ENCRYPTION_KEY_REF) is the secretbox
	// key spec "<id>=<secret ref>[,...]" that opens the sealed webhook URLs of notification
	// destinations (ADR-0135). It must name the same keys as notification-admin's
	// NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF, which seals them. Empty turns delivery
	// to destinations off: events are still stored and fanned out to the bell.
	SecretEncryptionKeys string

	// PprofEnabled mounts /debug/pprof/ on the metrics HTTP mux when true
	// (2026-09-26 perf-testing decision, mirroring cmd/iam-authz/cmd/audit-writer).
	// Off by default since it reveals runtime internals; opt in only for a
	// local load-test session.
	PprofEnabled bool

	// Retention is how long a notification is kept before it is deleted.
	Retention time.Duration
}

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL:             os.Getenv("NOTIFICATION_WORKER_DATABASE_URL"),
		JWKSURL:                 os.Getenv("NOTIFICATION_WORKER_JWKS_URL"),
		JWTIssuer:               os.Getenv("NOTIFICATION_WORKER_JWT_ISSUER"),
		JWTAudience:             envOrDefault("NOTIFICATION_WORKER_JWT_AUDIENCE", defaultJWTAudience),
		GRPCAddr:                envOrDefault("NOTIFICATION_WORKER_GRPC_ADDR", defaultGRPCAddr),
		MetricsAddr:             envOrDefault("NOTIFICATION_WORKER_METRICS_ADDR", defaultMetricsAddr),
		ServiceOperatorHTTPAddr: envOrDefault("NOTIFICATION_WORKER_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),

		// IAMPlatformAdminAddr empty turns fan-out off (mirrors
		// cmd/project-admin's AuditWriterAddr): a worker not yet configured
		// with IAM Admin/Authz credentials still ingests and stores
		// notification_events (Phase 3 behavior) rather than failing to
		// start.
		IAMPlatformAdminAddr: os.Getenv("NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR"),
		IAMAdminAddr:         os.Getenv("NOTIFICATION_WORKER_IAM_ADMIN_ADDR"),
		HydraTokenURL:        os.Getenv("NOTIFICATION_WORKER_HYDRA_TOKEN_URL"),
		HydraClientID:        os.Getenv("NOTIFICATION_WORKER_HYDRA_CLIENT_ID"),
		HydraClientSecret:    os.Getenv("NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET"),

		SecretEncryptionKeys: os.Getenv("NOTIFICATION_WORKER_SECRET_ENCRYPTION_KEY_REF"),

		AuthzNodeAgentSocketPath: envOrDefault("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOrDefault("NOTIFICATION_WORKER_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
	}
	if cfg.DatabaseURL == "" {
		return config{}, fmt.Errorf("notification-worker: missing required env var NOTIFICATION_WORKER_DATABASE_URL")
	}
	if cfg.JWKSURL == "" {
		return config{}, fmt.Errorf("notification-worker: missing required env var NOTIFICATION_WORKER_JWKS_URL")
	}
	if cfg.JWTIssuer == "" {
		return config{}, fmt.Errorf("notification-worker: missing required env var NOTIFICATION_WORKER_JWT_ISSUER")
	}
	// tokenverify skips the audience check for an empty audience, which would
	// let a gateway-audience token through, so a blank value is refused
	// rather than silently trimmed into "no check".
	if strings.TrimSpace(cfg.JWTAudience) == "" {
		return config{}, fmt.Errorf("notification-worker: NOTIFICATION_WORKER_JWT_AUDIENCE must not be blank")
	}
	// Fan-out is opt-in (see IAMPlatformAdminAddr's doc comment above), but
	// once opted in, the Hydra credentials it needs to authenticate with
	// are not optional: a worker that thinks fan-out is configured but
	// cannot actually authenticate would fail every PublishEvents call with
	// Internal (server.go's contract for a FanOut error) instead of never
	// starting.
	if cfg.IAMPlatformAdminAddr != "" {
		var missing []string
		for name, v := range map[string]string{
			"NOTIFICATION_WORKER_IAM_ADMIN_ADDR":      cfg.IAMAdminAddr,
			"NOTIFICATION_WORKER_HYDRA_TOKEN_URL":     cfg.HydraTokenURL,
			"NOTIFICATION_WORKER_HYDRA_CLIENT_ID":     cfg.HydraClientID,
			"NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET": cfg.HydraClientSecret,
		} {
			if v == "" {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return config{}, fmt.Errorf("notification-worker: NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR is set, so these are also required: %v", missing)
		}
	}

	retention, err := envconfig.PositiveDuration("NOTIFICATION_WORKER_RETENTION", notification.DefaultEventRetention)
	if err != nil {
		return config{}, fmt.Errorf("notification-worker: %w", err)
	}
	cfg.Retention = retention

	maxConns, err := envPositiveInt("NOTIFICATION_WORKER_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("notification-worker: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	if cfg.GRPCMaxConnectionAge, err = envPositiveDuration("NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE", defaultGRPCMaxConnectionAge); err != nil {
		return config{}, fmt.Errorf("notification-worker: %w", err)
	}
	if cfg.ShutdownTimeout, err = envPositiveDuration("NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, fmt.Errorf("notification-worker: %w", err)
	}

	pprofEnabled, err := envconfig.Bool("NOTIFICATION_WORKER_PPROF_ENABLED", false)
	if err != nil {
		return config{}, fmt.Errorf("notification-worker: %w", err)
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
