package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8098 and 9095-9097 are taken.
	defaultHTTPAddr                = ":8099"
	defaultServiceOperatorHTTPAddr = ":8100"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Release Service is
	// registered under as a trusted system service.
	defaultAuditSourceService = "release"
)

// config holds cmd/release-admin's env-derived wiring. The Kubernetes connection
// is not configured here: it follows the standard KUBECONFIG / in-cluster
// resolution (controller-runtime's GetConfig).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// Project Service and IAM should reach it, so this listener must never sit
	// behind the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to
	// self-grant project.environments.reader (ADR-0059 Decision 2).
	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API address, used for
	// GetEnvironment to find an Environment's workload cluster (ADR-0097).
	ProjectAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Release Service
	// as its own trusted ServiceAccount (Client Credentials Grant).
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit
	// recording off. AuditSourceService is the source_service sent, compared
	// exactly by the writer with the registered service_name.
	AuditWriterAddr    string
	AuditSourceService string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("RELEASE_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("RELEASE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("RELEASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("RELEASE_ADMIN_PROJECT_ADDR"),
		HydraTokenURL:            getenv("RELEASE_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("RELEASE_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("RELEASE_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("RELEASE_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("RELEASE_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("RELEASE_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
	}

	var missing []string
	for _, name := range []string{
		"RELEASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "RELEASE_ADMIN_PROJECT_ADDR",
		"RELEASE_ADMIN_HYDRA_TOKEN_URL", "RELEASE_ADMIN_HYDRA_CLIENT_ID", "RELEASE_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("release-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if cfg.AuditWriterAddr != "" {
		// The writer refuses every event whose source_service is not a lowercase
		// service name and the sender resends refused batches, so a bad name would
		// only surface as a growing queue. Fail at startup.
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("release-admin: RELEASE_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
		}
	}

	timeout := defaultShutdownTimeout
	if raw := getenv("RELEASE_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("release-admin: invalid RELEASE_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout
	return cfg, nil
}
