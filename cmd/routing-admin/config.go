package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8110 and 9095-9097 are taken.
	defaultHTTPAddr                = ":8111"
	defaultServiceOperatorHTTPAddr = ":8112"

	defaultShutdownTimeout = 20 * time.Second
	defaultVerifyInterval  = 15 * time.Second
	// defaultSyncInterval is how often PROVISIONING/DELETING rows are compared
	// with their CRDs; the sweep for deleted Applications asks every served
	// domain's cluster, so it runs far less often.
	defaultSyncInterval  = 30 * time.Second
	defaultSweepInterval = 10 * time.Minute
	defaultDatabaseConns = 5

	// defaultIssuerAllowedCAA is the CA whose absence in a domain's CAA records
	// is only warned about (ADR-0105).
	defaultIssuerAllowedCAA = "letsencrypt.org"

	// defaultAuditSourceService is the service_name Routing Service is
	// registered under for audit-writer ingest.
	defaultAuditSourceService = "routing"
	// defaultInternalProjectID is the seeded internal Project (ADR-0025):
	// events with no tenant Project (hostname blocks) are recorded under it.
	defaultInternalProjectID = "00000000-0000-0000-0000-000000000000"

	// probeSubdomain is the platform-owned name whose addresses are the
	// cluster's entry points (ADR-0104).
	probeSubdomain = "routing-probe"
)

// config holds cmd/routing-admin's env-derived wiring. The workload clusters'
// kubeconfigs follow kubeclient.NewRegistryFromEnv.
type config struct {
	DatabaseURL      string
	DatabaseMaxConns int32

	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029) and
	// RoutingPlatformAdminService: both are guarded by platform status claims
	// alone, so this listener must never sit behind the public Traefik
	// entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// ProjectAddr is Project Service's tenant API address, used to find a
	// Project's workload cluster (ADR-0097).
	ProjectAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to
	// self-grant project.projects.reader on OnProjectServiceEnabled. Empty
	// makes that call fail explicitly.
	IAMPlatformAdminAddr string

	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address, asked
	// whether the Task of a create is open (ADR-0157). Empty refuses a task_id.
	ProjectPlatformAdminAddr string
	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Routing
	// Service as its own trusted ServiceAccount (Client Credentials Grant).
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// AuditWriterAddr is audit-writer's gRPC address. Empty (the default)
	// turns audit recording off.
	AuditWriterAddr string
	// AuditSourceService is the source_service sent to audit-writer; it must
	// match the registered ServiceAccount's service name.
	AuditSourceService string
	// InternalProjectID scopes events that have no tenant Project.
	InternalProjectID string

	// NotificationWorkerAddr is notification-worker's gRPC address. Empty (the
	// default) turns notification publishing off. NotificationSourceService
	// must match the registered ServiceAccount's service name.
	NotificationWorkerAddr    string
	NotificationSourceService string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AppsBaseDomain is PLATFORM_APPS_BASE_DOMAIN: it and everything under it
	// belong to the platform.
	AppsBaseDomain string
	// ReservedDomains are further platform hostnames refused as custom domains.
	ReservedDomains []string
	// DNSResolvers are the recursive servers DNS verification asks.
	DNSResolvers []string
	// IssuerAllowedCAA is the issuer domain whose absence in CAA is only warned about.
	IssuerAllowedCAA string

	VerifyInterval  time.Duration
	SyncInterval    time.Duration
	SweepInterval   time.Duration
	ShutdownTimeout time.Duration
}

// ProbeHost is the platform-owned name whose addresses are the entry points.
func (c config) ProbeHost() string { return probeSubdomain + "." + c.AppsBaseDomain }

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		DatabaseURL:               getenv("ROUTING_ADMIN_DATABASE_URL"),
		HTTPAddr:                  envOr("ROUTING_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:   envOr("ROUTING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		ProjectAddr:               getenv("ROUTING_ADMIN_PROJECT_ADDR"),
		IAMPlatformAdminAddr:      getenv("ROUTING_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectPlatformAdminAddr:  getenv("ROUTING_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:             getenv("ROUTING_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:             getenv("ROUTING_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:         getenv("ROUTING_ADMIN_HYDRA_CLIENT_SECRET"),
		AuditWriterAddr:           getenv("ROUTING_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:        envOr("ROUTING_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		InternalProjectID:         envOr("ROUTING_ADMIN_INTERNAL_PROJECT_ID", defaultInternalProjectID),
		NotificationWorkerAddr:    getenv("ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR"),
		NotificationSourceService: envOr("ROUTING_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultAuditSourceService),
		AuthzNodeAgentSocketPath:  envOr("IAM_NODEAGENT_SOCKET_PATH", "/tmp/minerva-iam-authz.sock"),
		AuthzFallbackAddr:         envOr("ROUTING_ADMIN_AUTHZ_FALLBACK_ADDR", "localhost:9095"),
		AppsBaseDomain:            getenv("PLATFORM_APPS_BASE_DOMAIN"),
		ReservedDomains:           splitList(getenv("ROUTING_RESERVED_DOMAINS")),
		DNSResolvers:              splitList(getenv("ROUTING_DNS_RESOLVERS")),
		IssuerAllowedCAA:          envOr("ROUTING_ISSUER_ALLOWED_CAA", defaultIssuerAllowedCAA),
	}

	var missing []string
	for _, name := range []string{
		"ROUTING_ADMIN_DATABASE_URL", "ROUTING_ADMIN_PROJECT_ADDR",
		"ROUTING_ADMIN_HYDRA_TOKEN_URL", "ROUTING_ADMIN_HYDRA_CLIENT_ID", "ROUTING_ADMIN_HYDRA_CLIENT_SECRET",
		"PLATFORM_APPS_BASE_DOMAIN", "ROUTING_DNS_RESOLVERS",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("routing-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("routing-admin: ROUTING_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.AuditSourceService)
	}

	// Like the audit writer, the worker refuses a bad source_service and the
	// sender resends refused batches: fail at startup, not as a growing queue.
	if cfg.NotificationWorkerAddr != "" && !platformevents.ValidSourceService(cfg.NotificationSourceService) {
		return config{}, fmt.Errorf("routing-admin: ROUTING_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
	}

	var err error
	if cfg.VerifyInterval, err = positiveDuration(getenv, "ROUTING_ADMIN_VERIFY_INTERVAL", defaultVerifyInterval); err != nil {
		return config{}, err
	}
	if cfg.SyncInterval, err = positiveDuration(getenv, "ROUTING_ADMIN_SYNC_INTERVAL", defaultSyncInterval); err != nil {
		return config{}, err
	}
	if cfg.SweepInterval, err = positiveDuration(getenv, "ROUTING_ADMIN_SWEEP_INTERVAL", defaultSweepInterval); err != nil {
		return config{}, err
	}
	if cfg.ShutdownTimeout, err = positiveDuration(getenv, "ROUTING_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, err
	}
	conns := int64(defaultDatabaseConns)
	if raw := getenv("ROUTING_ADMIN_DATABASE_MAX_CONNS"); raw != "" {
		if conns, err = strconv.ParseInt(raw, 10, 32); err != nil || conns <= 0 {
			return config{}, fmt.Errorf("routing-admin: invalid ROUTING_ADMIN_DATABASE_MAX_CONNS %q: must be a positive integer", raw)
		}
	}
	cfg.DatabaseMaxConns = int32(conns)
	return cfg, nil
}

func positiveDuration(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	raw := getenv(key)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("routing-admin: invalid %s %q: must be a positive duration such as 30s", key, raw)
	}
	return d, nil
}

// splitList splits a comma-separated list, dropping blanks.
func splitList(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
