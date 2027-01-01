package main

import (
	"fmt"
	"os"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/pkg/platformevents"
)

// defaultDatabaseMaxConns replaces pgxpool's own library default
// (max(4, GOMAXPROCS)) with an explicit ceiling sized for Organization
// Service's low-frequency CRUD workload, mirroring cmd/project-admin's
// identical 2026-09-09 resource-minimization decision.
const defaultDatabaseMaxConns = 5

// defaultShutdownTimeout matches cmd/project-admin's/cmd/audit-admin's default.
const defaultShutdownTimeout = 20 * time.Second

// defaultAuditSourceService is the service_name Organization Service is
// registered under as a trusted system service (docs/guides/RUNBOOK.md), shared by
// both AuditSourceService and NotificationSourceService (one registered
// ServiceAccount, mirroring cmd/project-admin).
const defaultAuditSourceService = "organization"

// defaultInternalProjectID is the seeded internal Project (ADR-0025), the
// same fixed id cmd/audit-admin's own AUDIT_ADMIN_INTERNAL_PROJECT_ID
// defaults to.
const defaultInternalProjectID = "00000000-0000-0000-0000-000000000000"

// config holds cmd/organization-admin's env-derived wiring: its own
// Postgres, its two HTTP listeners, and the Hydra Client Credentials Grant
// it uses only to authenticate its own outbound audit/notification event
// sends. Unlike cmd/project-admin, Organization Service calls neither
// IamPlatformAdminService nor IAM Authz's CheckPermission (ADR-0058's
// self-contained membership model), so it has no other outbound caller.
type config struct {
	DatabaseURL string
	// DatabaseMaxConns bounds pgxpool's connection pool (see
	// defaultDatabaseMaxConns's doc comment).
	DatabaseMaxConns int32
	// HTTPAddr serves the public OrganizationService, behind Traefik.
	HTTPAddr string

	// InternalProjectID (ORGANIZATION_ADMIN_INTERNAL_PROJECT_ID) is the
	// platform-scope Project that Organization audit events are recorded
	// under (services/organization/audit.go's recordEvent): Organization
	// has no tenant project of its own (ADR-0058). Mirrors
	// cmd/audit-admin's identical AUDIT_ADMIN_INTERNAL_PROJECT_ID -
	// configurable rather than a hardcoded constant, so it can be
	// overridden if an environment ever seeds a different id.
	InternalProjectID string

	// JWKSURL/JWTIssuer/JWTAudience configure the Bearer-token verifier
	// PlatformHTTPAddr's OrganizationPlatformAdminService listener uses to
	// authenticate its callers directly (services/organization's
	// NewPlatformAuthInterceptor, ADR-0049 Decision 3): this listener sits
	// off the public Traefik entrypoint, so - like cmd/mcp-adapter and
	// cmd/audit-writer, the same "Traefikを経由しないサービス" case - it
	// cannot rely on ForwardAuth to have already turned the caller's bearer
	// token into X-Minerva-Principal-* headers. JWTAudience must match
	// hydralogin.GatewayAudience (the fixed value every first-party
	// trusted-ServiceAccount token already carries, mirrors
	// cmd/mcp-adapter/config.go's identical comment) - IAM Admin's and
	// Project Service's dialOrganizationPlatformAdmin reuse their own
	// gateway-audience trusted-ServiceAccount token, minting no separate one.
	JWKSURL     string
	JWTIssuer   string
	JWTAudience string

	// PlatformHTTPAddr serves OrganizationPlatformAdminService (Phase 3):
	// only Project Service's CreateProject/ListProjects should ever reach
	// it, so this listener must never sit behind the public Traefik
	// entrypoint HTTPAddr is exposed through. Unlike cmd/project-admin's
	// ServiceOperatorHTTPAddr, this process never serves
	// ServiceOperatorService itself: Organization Service is never a target
	// of IAM's per-project EnableService flow (ADR-0058 - it sits above
	// Project, used before any Project exists), the same reason
	// cmd/notification-admin's own PlatformHTTPAddr omits it.
	PlatformHTTPAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate
	// Organization Service's own trusted ServiceAccount (ADR-0025) for its
	// outbound audit/notification event sends only (ingest audience,
	// ADR-0050) - left empty, both AuditWriterAddr and NotificationWorkerAddr
	// default to off, and neither sender ever needs them.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// IAMPlatformAddr is IamPlatformAdminService's address (iam-admin's platform
	// listener). When set, excluding a member also removes their RoleBindings from
	// the Organization's Projects (ADR-0139), authenticated as this service's
	// trusted ServiceAccount (the Hydra* values above). Empty leaves the access in
	// place, so a deployment that runs without IAM's platform listener still works;
	// production sets it.
	IAMPlatformAddr string

	// AuditWriterAddr is audit-writer's gRPC address. Empty (the default)
	// turns audit recording off.
	AuditWriterAddr string
	// AuditSourceService is the source_service Organization Service sends.
	// The writer compares it, exactly, with the service_name the Operator
	// registered the trusted ServiceAccount under (not the OTel service
	// name). Default: defaultAuditSourceService.
	AuditSourceService string

	// NotificationWorkerAddr is notification-worker's gRPC address. Empty
	// (the default) turns notification publishing off.
	NotificationWorkerAddr string
	// NotificationSourceService mirrors AuditSourceService exactly (same
	// registered ServiceAccount, same name). Default: defaultAuditSourceService.
	NotificationSourceService string

	// ShutdownTimeout bounds how long SIGTERM/SIGINT waits for in-flight
	// requests to finish before the connections are closed.
	ShutdownTimeout time.Duration
}

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL:       os.Getenv("ORGANIZATION_ADMIN_DATABASE_URL"),
		HTTPAddr:          envOrDefault("ORGANIZATION_ADMIN_HTTP_ADDR", ":8093"),
		PlatformHTTPAddr:  envOrDefault("ORGANIZATION_ADMIN_PLATFORM_HTTP_ADDR", ":8094"),
		InternalProjectID: envOrDefault("ORGANIZATION_ADMIN_INTERNAL_PROJECT_ID", defaultInternalProjectID),

		JWKSURL:     os.Getenv("ORGANIZATION_ADMIN_JWKS_URL"),
		JWTIssuer:   os.Getenv("ORGANIZATION_ADMIN_JWT_ISSUER"),
		JWTAudience: os.Getenv("ORGANIZATION_ADMIN_JWT_AUDIENCE"),

		HydraTokenURL:     os.Getenv("ORGANIZATION_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:     os.Getenv("ORGANIZATION_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret: os.Getenv("ORGANIZATION_ADMIN_HYDRA_CLIENT_SECRET"),

		IAMPlatformAddr:    os.Getenv("ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR"),
		AuditWriterAddr:    os.Getenv("ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService: envOrDefault("ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),

		NotificationWorkerAddr:    os.Getenv("ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR"),
		NotificationSourceService: envOrDefault("ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultAuditSourceService),
	}

	// The writer/worker refuse every event whose source_service is not a
	// lowercase service name, and the sender resends refused batches, so a
	// bad name would surface only as a growing queue and dropped events.
	// Fail at startup instead - but only when the corresponding sender is
	// on, so a stray value cannot stop a deployment that does not use it.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("organization-admin: ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.AuditSourceService)
	}
	if cfg.NotificationWorkerAddr != "" && !platformevents.ValidSourceService(cfg.NotificationSourceService) {
		return config{}, fmt.Errorf("organization-admin: ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
	}

	if cfg.IAMPlatformAddr != "" && (cfg.HydraTokenURL == "" || cfg.HydraClientID == "" || cfg.HydraClientSecret == "") {
		return config{}, fmt.Errorf("organization-admin: ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR needs ORGANIZATION_ADMIN_HYDRA_TOKEN_URL, ORGANIZATION_ADMIN_HYDRA_CLIENT_ID and ORGANIZATION_ADMIN_HYDRA_CLIENT_SECRET: it calls IAM as the trusted ServiceAccount")
	}

	if cfg.DatabaseURL == "" {
		return config{}, fmt.Errorf("organization-admin: missing required env var: ORGANIZATION_ADMIN_DATABASE_URL")
	}

	// Unlike AuditWriterAddr/NotificationWorkerAddr above, the token verifier
	// is not opt-in: PlatformHTTPAddr's listener always starts, so a missing
	// verifier config would otherwise silently make every one of its RPCs
	// unreachable (NewPlatformAuthInterceptor panics on a nil verifier
	// instead - fail at startup, not on the first real caller).
	var missingJWTVars []string
	for name, v := range map[string]string{
		"ORGANIZATION_ADMIN_JWKS_URL":     cfg.JWKSURL,
		"ORGANIZATION_ADMIN_JWT_ISSUER":   cfg.JWTIssuer,
		"ORGANIZATION_ADMIN_JWT_AUDIENCE": cfg.JWTAudience,
	} {
		if v == "" {
			missingJWTVars = append(missingJWTVars, name)
		}
	}
	if len(missingJWTVars) > 0 {
		return config{}, fmt.Errorf("organization-admin: missing required env vars: %v", missingJWTVars)
	}

	maxConns, err := envPositiveIntOrDefault("ORGANIZATION_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("organization-admin: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	if cfg.ShutdownTimeout, err = envPositiveDuration("ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, fmt.Errorf("organization-admin: %w", err)
	}

	return cfg, nil
}

// envPositiveDuration parses key as a positive duration such as "30s",
// returning def if unset. Mirrors cmd/project-admin/config.go's helper.
func envPositiveDuration(key string, def time.Duration) (time.Duration, error) {
	return envconfig.PositiveDuration(key, def)
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}

// envPositiveIntOrDefault parses key as a positive integer, returning def if
// unset. Mirrors cmd/project-admin/config.go's identical helper.
func envPositiveIntOrDefault(key string, def int) (int, error) {
	return envconfig.PositiveInt(key, def)
}
