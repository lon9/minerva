package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8105 are taken.
	defaultHTTPAddr                = ":8106"
	defaultServiceOperatorHTTPAddr = ":8107"

	defaultShutdownTimeout = 20 * time.Second

	etcdEncryptionConfirmed      = "confirmed"
	etcdEncryptionDisabledForDev = "disabled-for-dev"

	// defaultGCInterval is how often unreferenced ConfigRevisions and orphan
	// Secrets are swept; defaultRevisionRetentionCount is ADR-0078's per-config
	// number of newest revisions that are never collected.
	defaultGCInterval             = time.Hour
	defaultRevisionRetentionCount = 10

	// defaultAuditSourceService is the service_name Config Service is
	// registered under as a trusted system service.
	defaultAuditSourceService = "config"
)

// config holds cmd/config-admin's env-derived wiring. The Kubernetes
// connection is not configured here: it follows the standard KUBECONFIG /
// in-cluster resolution (controller-runtime's GetConfig).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// Project Service and IAM should reach it, so this listener must never sit
	// behind the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to
	// self-grant project.environments.reader (ADR-0059 Decision 2).
	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API address (in production the
	// Traefik public entryPoint, so ForwardAuth resolves the token to a
	// principal), used for GetEnvironment.
	ProjectAddr string

	// SecretPlatformAddr is Secret Service's internal SecretPlatformService address,
	// through which secretRefs are read for the caller (ADR-0156). Empty refuses them.
	SecretPlatformAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Config
	// Service as its own trusted ServiceAccount (Client Credentials Grant).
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

	// EtcdEncryptionDisabledForDev is true when the operator declared
	// CONFIG_ADMIN_ETCD_ENCRYPTION=disabled-for-dev. Secret values are stored as
	// K8s Secrets, so etcd encryption at rest is a required deployment
	// precondition (ADR-0078, ADR-0082); the process cannot observe the
	// apiserver's configuration, so the operator must declare it.
	EtcdEncryptionDisabledForDev bool

	// GCInterval is the ConfigRevision garbage-collection period;
	// RevisionRetentionCount is how many of a config's newest revisions it keeps.
	GCInterval             time.Duration
	RevisionRetentionCount int

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("CONFIG_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("CONFIG_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("CONFIG_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("CONFIG_ADMIN_PROJECT_ADDR"),
		SecretPlatformAddr:       getenv("CONFIG_ADMIN_SECRET_PLATFORM_ADDR"),
		HydraTokenURL:            getenv("CONFIG_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("CONFIG_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("CONFIG_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("CONFIG_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("CONFIG_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("CONFIG_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
	}

	var missing []string
	for _, name := range []string{
		"CONFIG_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "CONFIG_ADMIN_PROJECT_ADDR",
		"CONFIG_ADMIN_HYDRA_TOKEN_URL", "CONFIG_ADMIN_HYDRA_CLIENT_ID", "CONFIG_ADMIN_HYDRA_CLIENT_SECRET", "CONFIG_ADMIN_ETCD_ENCRYPTION",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("config-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	// The writer refuses every event whose source_service is not a lowercase
	// service name and the sender resends refused batches, so a bad name would
	// only surface as a growing queue. Fail at startup, but only when audit is on.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("config-admin: CONFIG_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	switch getenv("CONFIG_ADMIN_ETCD_ENCRYPTION") {
	case etcdEncryptionConfirmed:
	case etcdEncryptionDisabledForDev:
		cfg.EtcdEncryptionDisabledForDev = true
	default:
		return config{}, fmt.Errorf("config-admin: CONFIG_ADMIN_ETCD_ENCRYPTION must be %q (etcd encryption at rest is enabled) or %q (development cluster only), got %q",
			etcdEncryptionConfirmed, etcdEncryptionDisabledForDev, getenv("CONFIG_ADMIN_ETCD_ENCRYPTION"))
	}

	gcInterval := defaultGCInterval
	if raw := getenv("CONFIG_ADMIN_GC_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("config-admin: invalid CONFIG_ADMIN_GC_INTERVAL %q: must be a positive duration such as 1h", raw)
		}
		gcInterval = d
	}
	cfg.GCInterval = gcInterval
	retention := defaultRevisionRetentionCount
	if raw := getenv("CONFIG_ADMIN_REVISION_RETENTION_COUNT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("config-admin: invalid CONFIG_ADMIN_REVISION_RETENTION_COUNT %q: must be a positive integer", raw)
		}
		retention = n
	}
	cfg.RevisionRetentionCount = retention

	timeout := defaultShutdownTimeout
	if raw := getenv("CONFIG_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("config-admin: invalid CONFIG_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout
	return cfg, nil
}
