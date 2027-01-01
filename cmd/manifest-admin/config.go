package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/manifest"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host).
	defaultHTTPAddr                = ":8134"
	defaultServiceOperatorHTTPAddr = ":8135"
	// An apply in flight is given this long to finish on shutdown.
	defaultShutdownTimeout = 20 * time.Second
	defaultDatabaseConns   = 10
	// defaultAuditSourceService is the service_name the manifest service is
	// registered under; audit-writer compares it exactly.
	defaultAuditSourceService = "manifest"
)

// config holds cmd/manifest-admin's env-derived wiring.
type config struct {
	// HTTPAddr serves ManifestService behind Traefik. It trusts ForwardAuth's
	// principal headers, so only Traefik may reach it.
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029) and must
	// never sit behind the public entrypoint.
	ServiceOperatorHTTPAddr string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// GatewayURL (MANIFEST_ADMIN_GATEWAY_URL) is the public gateway (host:port)
	// that resources are read and written through, with the caller's token.
	GatewayURL string

	// DatabaseURL holds the registered templates, nothing else.
	DatabaseURL      string
	DatabaseMaxConns int32

	// OrganizationPlatformAdminAddr and ProjectPlatformAdminAddr
	// (MANIFEST_ADMIN_{ORGANIZATION,PROJECT}_PLATFORM_ADMIN_ADDR) answer who
	// owns an Organization and which one a Project is in. Both or neither:
	// without them templates are not published to an Organization.
	OrganizationPlatformAdminAddr string
	ProjectPlatformAdminAddr      string

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit
	// recording off. The Hydra credential is this service's own trusted
	// ServiceAccount, used to send audit events and to call the platform APIs.
	AuditWriterAddr    string
	AuditSourceService string
	HydraTokenURL      string
	HydraClientID      string
	HydraClientSecret  string

	Limits          manifest.Limits
	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	envOr := envconfig.From(getenv).OrDefault
	cfg := config{
		HTTPAddr:                 envOr("MANIFEST_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("MANIFEST_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", "/tmp/minerva-iam-authz.sock"),
		AuthzFallbackAddr:        envOr("MANIFEST_ADMIN_AUTHZ_FALLBACK_ADDR", "localhost:9095"),
		GatewayURL:               getenv("MANIFEST_ADMIN_GATEWAY_URL"),

		OrganizationPlatformAdminAddr: getenv("MANIFEST_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR"),
		ProjectPlatformAdminAddr:      getenv("MANIFEST_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		Limits:                        manifest.DefaultLimits,
		DatabaseURL:                   getenv("MANIFEST_ADMIN_DATABASE_URL"),
		AuditWriterAddr:               getenv("MANIFEST_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:            envOr("MANIFEST_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		HydraTokenURL:                 getenv("MANIFEST_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:                 getenv("MANIFEST_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:             getenv("MANIFEST_ADMIN_HYDRA_CLIENT_SECRET"),
		ShutdownTimeout:               defaultShutdownTimeout,
	}
	required := []string{"MANIFEST_ADMIN_GATEWAY_URL", "MANIFEST_ADMIN_DATABASE_URL"}
	publishing := cfg.OrganizationPlatformAdminAddr != "" || cfg.ProjectPlatformAdminAddr != ""
	if publishing {
		required = append(required, "MANIFEST_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR", "MANIFEST_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR")
	}
	if publishing || cfg.AuditWriterAddr != "" {
		required = append(required, "MANIFEST_ADMIN_HYDRA_TOKEN_URL", "MANIFEST_ADMIN_HYDRA_CLIENT_ID", "MANIFEST_ADMIN_HYDRA_CLIENT_SECRET")
	}
	if cfg.AuditWriterAddr != "" {
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("manifest-admin: MANIFEST_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name", cfg.AuditSourceService)
		}
	}
	var missing []string
	for _, name := range required {
		if strings.TrimSpace(getenv(name)) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("manifest-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}
	conns := defaultDatabaseConns
	for name, target := range map[string]*int{
		"MANIFEST_ADMIN_DATABASE_MAX_CONNS": &conns,
		"MANIFEST_ADMIN_MAX_CONCURRENT":     &cfg.Limits.MaxConcurrent,
		"MANIFEST_ADMIN_MAX_RESOURCES":      &cfg.Limits.MaxResources,
	} {
		if raw := getenv(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				return config{}, fmt.Errorf("manifest-admin: invalid %s %q: must be a positive integer", name, raw)
			}
			*target = n
		}
	}
	cfg.DatabaseMaxConns = int32(min(conns, math.MaxInt32))
	if raw := getenv("MANIFEST_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("manifest-admin: invalid MANIFEST_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		cfg.ShutdownTimeout = d
	}
	return cfg, nil
}
