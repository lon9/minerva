package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/workloadobs"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs them all on one
	// host).
	defaultHTTPAddr                = ":8119"
	defaultServiceOperatorHTTPAddr = ":8120"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Database Service is registered under as a
	// trusted system service.
	defaultAuditSourceService = "database"

	// Where each workload cluster runs Prometheus (deploy/helm/prometheus).
	defaultPrometheusNamespace = "monitoring"
	defaultPrometheusService   = "prometheus"
	defaultPrometheusPort      = "9090"
)

// config holds cmd/database-admin's env-derived wiring. The Kubernetes connection is not
// configured here: it follows PLATFORM_KUBE_CLUSTERS_DIR and then the standard KUBECONFIG /
// in-cluster resolution (pkg/kubeclient).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029) and the Operator-only
	// DatabasePlatformAdminService: only Project Service, IAM and Operators should reach it, so
	// this listener must never sit behind the public Traefik entrypoint HTTPAddr is exposed
	// through.
	ServiceOperatorHTTPAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to self-grant
	// project.environments.reader (ADR-0059 Decision 2).
	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API address, used for GetEnvironment to find an
	// Environment's workload cluster (ADR-0097).
	ProjectAddr string
	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address (project-admin's
	// internal listener), used to reserve Database quota (ADR-0097). Empty turns the quota off.
	ProjectPlatformAdminAddr string
	// StoragePlatformAdminAddr is StoragePlatformAdminService's address, used to schedule a
	// deleted Database's backups for removal (ADR-0118). It must authenticate as the same
	// trusted service as database-backup-credentials, which owns the bucket. Empty turns the
	// cleanup off, and deleted Databases' backups then stay.
	StoragePlatformAdminAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Database Service as its own
	// trusted ServiceAccount (Client Credentials Grant).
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

	// StorageClass is the class Databases are provisioned from, when it is not the cluster's
	// default; volume expansion is checked against it.
	StorageClass string

	// UsageEnabled turns GetUsage on. Prometheus is then read through each workload cluster's
	// apiserver service proxy, so the credential needs the services/proxy RBAC on it.
	UsageEnabled bool
	Prometheus   workloadobs.ProxyTarget

	// Limits are the per-Project ceilings on Databases.
	Limits database.Limits

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("DATABASE_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("DATABASE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("DATABASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("DATABASE_ADMIN_PROJECT_ADDR"),
		ProjectPlatformAdminAddr: getenv("DATABASE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		StoragePlatformAdminAddr: getenv("DATABASE_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("DATABASE_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("DATABASE_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("DATABASE_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("DATABASE_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("DATABASE_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("DATABASE_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		StorageClass:             strings.TrimSpace(getenv("DATABASE_ADMIN_STORAGE_CLASS")),
		Limits:                   database.DefaultLimits,
		Prometheus: workloadobs.ProxyTarget{
			Namespace: envOr("DATABASE_ADMIN_PROMETHEUS_NAMESPACE", defaultPrometheusNamespace),
			Service:   envOr("DATABASE_ADMIN_PROMETHEUS_SERVICE", defaultPrometheusService),
			Port:      envOr("DATABASE_ADMIN_PROMETHEUS_PORT", defaultPrometheusPort),
		},
	}

	var missing []string
	for _, name := range []string{
		"DATABASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "DATABASE_ADMIN_PROJECT_ADDR",
		"DATABASE_ADMIN_HYDRA_TOKEN_URL", "DATABASE_ADMIN_HYDRA_CLIENT_ID", "DATABASE_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("database-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	// The writer refuses every event whose source_service is not a lowercase service name and
	// the sender resends refused batches, so a bad name would only surface as a growing queue.
	// Fail at startup, but only when audit is on.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("database-admin: DATABASE_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	if raw := getenv("DATABASE_ADMIN_USAGE_ENABLED"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return config{}, fmt.Errorf("database-admin: invalid DATABASE_ADMIN_USAGE_ENABLED %q: must be true or false", raw)
		}
		cfg.UsageEnabled = enabled
	}
	if cfg.UsageEnabled {
		if err := cfg.Prometheus.Validate(); err != nil {
			return config{}, fmt.Errorf("database-admin: invalid DATABASE_ADMIN_PROMETHEUS_NAMESPACE/_SERVICE/_PORT: %w", err)
		}
	}

	for _, limit := range []struct {
		env string
		dst *int
	}{
		{"DATABASE_ADMIN_MAX_DATABASES", &cfg.Limits.MaxDatabases},
		{"DATABASE_ADMIN_MAX_TOTAL_STORAGE_GB", &cfg.Limits.MaxTotalStorageGB},
		{"DATABASE_ADMIN_MAX_HIGH_AVAILABILITY", &cfg.Limits.MaxHighAvailability},
	} {
		n, err := env.PositiveInt(limit.env, *limit.dst)
		if err != nil {
			return config{}, fmt.Errorf("database-admin: %w", err)
		}
		*limit.dst = n
	}

	shutdownTimeout, err := env.PositiveDuration("DATABASE_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	if err != nil {
		return config{}, fmt.Errorf("database-admin: %w", err)
	}
	cfg.ShutdownTimeout = shutdownTimeout
	return cfg, nil
}
