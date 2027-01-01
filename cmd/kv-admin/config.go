package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/kv"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs them all on one host).
	defaultHTTPAddr                = ":8128"
	defaultServiceOperatorHTTPAddr = ":8129"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name KV Service is registered under as a trusted
	// system service.
	defaultAuditSourceService = "kv"
)

// config holds cmd/kv-admin's env-derived wiring. The Kubernetes connection is not configured
// here: it follows PLATFORM_KUBE_CLUSTERS_DIR and then the standard KUBECONFIG / in-cluster
// resolution (pkg/kubeclient).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only Project Service,
	// IAM and Operators should reach it, so this listener must never sit behind the public
	// Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to self-grant
	// project.environments.reader (ADR-0059 Decision 2).
	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API address, used for GetEnvironment to find an
	// Environment's workload cluster (ADR-0097).
	ProjectAddr string
	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address (project-admin's
	// internal listener), used to reserve KV quota (ADR-0097). Empty turns the quota off.
	ProjectPlatformAdminAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate KV Service as its own trusted
	// ServiceAccount (Client Credentials Grant).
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

	// Limits are the per-Project ceilings on KVStores.
	Limits kv.Limits

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("KV_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("KV_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("KV_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("KV_ADMIN_PROJECT_ADDR"),
		ProjectPlatformAdminAddr: getenv("KV_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("KV_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("KV_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("KV_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("KV_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("KV_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("KV_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		Limits:                   kv.DefaultLimits,
	}

	var missing []string
	for _, name := range []string{
		"KV_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "KV_ADMIN_PROJECT_ADDR",
		"KV_ADMIN_HYDRA_TOKEN_URL", "KV_ADMIN_HYDRA_CLIENT_ID", "KV_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("kv-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	// The writer refuses every event whose source_service is not a lowercase service name and
	// the sender resends refused batches, so a bad name would only surface as a growing queue.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("kv-admin: KV_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	for _, limit := range []struct {
		env string
		dst *int
	}{
		{"KV_ADMIN_MAX_KVSTORES", &cfg.Limits.MaxKVStores},
		{"KV_ADMIN_MAX_TOTAL_MAXMEMORY_MIB", &cfg.Limits.MaxTotalMaxmemoryMiB},
	} {
		n, err := env.PositiveInt(limit.env, *limit.dst)
		if err != nil {
			return config{}, fmt.Errorf("kv-admin: %w", err)
		}
		*limit.dst = n
	}

	shutdownTimeout, err := env.PositiveDuration("KV_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	if err != nil {
		return config{}, fmt.Errorf("kv-admin: %w", err)
	}
	cfg.ShutdownTimeout = shutdownTimeout
	return cfg, nil
}
