package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/project"
)

// defaultDatabaseMaxConns replaces pgxpool's own library default
// (max(4, GOMAXPROCS), which scales with the host's CPU count rather than
// this service's actual load) with an explicit ceiling sized for Project
// Service's low-frequency CRUD workload (2026-09-09 resource-minimization
// architecture decision; see this package's doc comment in main.go).
const defaultDatabaseMaxConns = 5

// config holds cmd/project-admin's env-derived wiring: its own Postgres,
// IamPlatformAdminService's gRPC address, and the Client Credentials Grant
// it uses to authenticate as its own trusted ServiceAccount (ADR-0025,
// project-service-design.md 3章).
type config struct {
	DatabaseURL string
	// DatabaseMaxConns bounds pgxpool's connection pool (see
	// defaultDatabaseMaxConns's doc comment for why this is explicit rather
	// than left at pgxpool's own default).
	DatabaseMaxConns int32
	HTTPAddr         string

	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// IAM's InitializeServiceCatalog should ever reach it, so like
	// cmd/iam-admin's PlatformHTTPAddr this listener must never sit behind
	// the public Traefik entrypoint HTTPAddr is exposed through. Its default
	// port must stay distinct from :8081/:8082/:8083 (IAM Admin's HTTPAddr,
	// Project Admin's own HTTPAddr, and IAM Admin's PlatformHTTPAddr,
	// respectively) since local dev runs every cmd/ process on one host.
	ServiceOperatorHTTPAddr string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address (ADR-0025):
	// in production this is Traefik's internal-only entryPoint routed to
	// iam-admin's IamPlatformAdminService listener
	// (deploy/helm/traefik/dynamic/platform-admin-routers.yml), never IAM Admin's public
	// IamAdminService gRPC port directly - GrantProjectAdminRole lives on
	// IamPlatformAdminService, not IamAdminService (see
	// services/project/iam_owner_granter.go).
	IAMPlatformAdminAddr string

	// OrganizationPlatformAdminAddr is OrganizationPlatformAdminService's
	// address (ADR-0058 Decision 6): in production this is Traefik's
	// internal-only entryPoint routed to cmd/organization-admin's
	// PlatformHTTPAddr listener, never Organization Service's public
	// OrganizationService port directly. CreateProject calls CheckMembership
	// on it (Decision 4), ListProjects calls
	// ListOrganizationIDsForPrincipal (Decision 5) - authenticated with the
	// same trusted-ServiceAccount token dialIAMPlatformAdmin already uses
	// (ADR-0049's claim-based trust is not audience-scoped).
	OrganizationPlatformAdminAddr string

	// ApplicationPlatformAddr is ApplicationPlatformService's address, through
	// Traefik's internal-only entryPoint (ForwardAuth injects the trusted-service
	// headers there). GetEnvironment and ListEnvironments call
	// GetEnvironmentStatus on it to fill Environment.status (IMP-44). Optional:
	// empty leaves the status unset.
	ApplicationPlatformAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Project
	// Service via Hydra's Client Credentials Grant (iam-service-design.md
	// 7章's ServiceAccount pattern) - the resulting token's principal must be
	// a ServiceAccount registered in IAM's trusted_system_services (ADR-0025,
	// via IamPlatformAdminService.RegisterTrustedSystemService) for
	// GrantProjectAdminRole to succeed.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// AuthzNodeAgentSocketPath/AuthzFallbackAddr configure Project Service's
	// own pkg/authz.Client (docs/todo/project-service-implementation-todo.md's
	// "known gap": Project Service's own RPCs called no CheckPermission at
	// all): dialed against the local Node Agent's UDS first, falling back to
	// IAM Authz directly if that socket is unreachable (design doc 6.6) -
	// the same path cmd/iam-admin's own requirePermission guard uses. The
	// socket path env var is intentionally not PROJECT_ADMIN-prefixed, for
	// the same reason cmd/iam-admin/config.go's isn't: it names a node-local
	// resource shared by every pkg/authz.Dial caller on the same node.
	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AuditWriterAddr is audit-writer's gRPC address. Empty (the default)
	// turns audit recording off. When set, Project Service sends its events
	// authenticated with HydraClientID/HydraClientSecret for the ingest
	// audience (ADR-0050), so that ServiceAccount must be registered as a
	// trusted system service (see docs/guides/RUNBOOK.md "Adding an ingest sender").
	AuditWriterAddr string
	// AuditSourceService is the source_service Project Service sends. The
	// writer compares it, exactly, with the service_name the Operator
	// registered the trusted ServiceAccount under, so it is not the OTel
	// service name ("project-admin"). Default: defaultAuditSourceService.
	AuditSourceService string

	// NotificationWorkerAddr is notification-worker's gRPC address
	// (notification-service-design.md 3章, docs/todo/notification-service-implementation-todo.md
	// Phase 7). Empty (the default) turns notification publishing off. When
	// set, Project Service sends project.created/project.deleted events
	// authenticated with HydraClientID/HydraClientSecret for
	// platformevents.IngestAudience - the same trusted ServiceAccount
	// AuditWriterAddr uses, now granted both ingest audiences (see
	// docs/todo/notification-service-implementation-todo.md's resolved multi-audience
	// gap), so no separate registration step is needed beyond what audit
	// already requires.
	NotificationWorkerAddr string

	// NATSURL is the NATS JetStream server Project Service publishes Project
	// lifecycle state to (ADR-0090). Empty (the default) turns publishing off,
	// like audit and notifications. NATSReplicas is the replica count of the
	// streams it ensures: 1 for a single dev node, 3 in production (ADR-0045).
	NATSURL      string
	NATSReplicas int
	// NotificationSourceService is the source_service Project Service sends to
	// notification-worker. Mirrors AuditSourceService exactly (same registered
	// ServiceAccount, same name): the worker compares it with the service_name
	// the Operator registered the trusted ServiceAccount under, not the OTel
	// service name. Default: defaultAuditSourceService.
	NotificationSourceService string

	// ClustersFile is the path of the workload cluster list, a JSON file read
	// from PROJECT_ADMIN_CLUSTERS_FILE (ADR-0097: clusters are registered by
	// configuration). Empty leaves the migration-seeded "default" cluster as
	// is. The list is read again while the service runs, and each change
	// upserts the clusters (project.ClusterListFile); a cluster no longer
	// listed is never removed.
	ClustersFile string
	// DefaultClusterUnused says this Platform runs no workloads of its own, so
	// the bundled "default" cluster is kept DRAINING and cannot be activated.
	DefaultClusterUnused bool

	// Capacity are the settings of the capacity notices (ADR-0146,
	// PROJECT_ADMIN_CAPACITY_*).
	Capacity project.CapacitySettings

	// AlertmanagerURL is the Alertmanager base URL ListFiringAlerts reads
	// (DES-24). Empty leaves the RPC Unimplemented.
	AlertmanagerURL string

	// ShutdownTimeout bounds how long SIGTERM/SIGINT waits for in-flight
	// requests to finish before the connections are closed. Keep it below the
	// pod's terminationGracePeriodSeconds, together with recorderlife.ShutdownTimeout
	// (the queued-event flush that follows the drain).
	ShutdownTimeout time.Duration
}

// defaultShutdownTimeout matches cmd/audit-admin's default.
const defaultShutdownTimeout = 20 * time.Second

// defaultAuditSourceService is the service_name Project Service is registered
// under as a trusted system service (docs/guides/RUNBOOK.md, ServiceOperatorService
// routing).
const defaultAuditSourceService = "project"

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL:                   os.Getenv("PROJECT_ADMIN_DATABASE_URL"),
		HTTPAddr:                      envOrDefault("PROJECT_ADMIN_HTTP_ADDR", ":8082"),
		ServiceOperatorHTTPAddr:       envOrDefault("PROJECT_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", ":8084"),
		IAMPlatformAdminAddr:          os.Getenv("PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		OrganizationPlatformAdminAddr: os.Getenv("PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR"),
		ApplicationPlatformAddr:       os.Getenv("PROJECT_ADMIN_APPLICATION_PLATFORM_ADDR"),

		HydraTokenURL:     os.Getenv("PROJECT_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:     os.Getenv("PROJECT_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret: os.Getenv("PROJECT_ADMIN_HYDRA_CLIENT_SECRET"),

		AuthzNodeAgentSocketPath: envOrDefault("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOrDefault("PROJECT_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),

		AuditWriterAddr:    os.Getenv("PROJECT_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService: envOrDefault("PROJECT_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),

		NotificationWorkerAddr:    os.Getenv("PROJECT_ADMIN_NOTIFICATION_WORKER_ADDR"),
		NotificationSourceService: envOrDefault("PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultAuditSourceService),

		NATSURL: os.Getenv("PROJECT_ADMIN_NATS_URL"),

		AlertmanagerURL: os.Getenv("PROJECT_ADMIN_ALERTMANAGER_URL"),
	}

	replicas, err := envIntOrDefault("PROJECT_ADMIN_NATS_REPLICAS", defaultNATSReplicas)
	if err != nil {
		return config{}, err
	}
	cfg.NATSReplicas = replicas

	// The writer refuses every event whose source_service is not a lowercase
	// service name, and the sender resends refused batches, so a bad name would
	// surface only as a growing queue and dropped events. Fail at startup
	// instead - but only when audit is on, so a stray value cannot stop a
	// deployment that does not use it.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("project-admin: PROJECT_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.AuditSourceService)
	}
	// Same check for notification-worker, only when notifications are on.
	if cfg.NotificationWorkerAddr != "" && !platformevents.ValidSourceService(cfg.NotificationSourceService) {
		return config{}, fmt.Errorf("project-admin: PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
	}

	cfg.ClustersFile = os.Getenv("PROJECT_ADMIN_CLUSTERS_FILE")

	switch v := os.Getenv("PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED"); v {
	case "", "false":
	case "true":
		cfg.DefaultClusterUnused = true
	default:
		return config{}, fmt.Errorf(`project-admin: PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED %q must be "true" or "false"`, v)
	}

	if cfg.Capacity, err = loadCapacitySettings(); err != nil {
		return config{}, fmt.Errorf("project-admin: %w", err)
	}

	var missing []string
	for name, v := range map[string]string{
		"PROJECT_ADMIN_DATABASE_URL":                     cfg.DatabaseURL,
		"PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR":          cfg.IAMPlatformAdminAddr,
		"PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR": cfg.OrganizationPlatformAdminAddr,
		"PROJECT_ADMIN_HYDRA_TOKEN_URL":                  cfg.HydraTokenURL,
		"PROJECT_ADMIN_HYDRA_CLIENT_ID":                  cfg.HydraClientID,
		"PROJECT_ADMIN_HYDRA_CLIENT_SECRET":              cfg.HydraClientSecret,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("project-admin: missing required env vars: %v", missing)
	}

	maxConns, err := envPositiveIntOrDefault("PROJECT_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("project-admin: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	if cfg.ShutdownTimeout, err = envPositiveDuration("PROJECT_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, fmt.Errorf("project-admin: %w", err)
	}

	return cfg, nil
}

// envPositiveDuration parses key as a positive duration such as "30s",
// returning def if unset. Mirrors cmd/audit-admin/config.go's helper.
func envPositiveDuration(key string, def time.Duration) (time.Duration, error) {
	return envconfig.PositiveDuration(key, def)
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}

// envPositiveIntOrDefault parses key as a positive integer, returning def if
// unset. Mirrors cmd/iam-authz/config.go's identical helper.
func envPositiveIntOrDefault(key string, def int) (int, error) {
	return envconfig.PositiveInt(key, def)
}

const defaultNATSReplicas = 1

// envIntOrDefault reads a positive integer from the environment, or def when
// the variable is unset.
func envIntOrDefault(name string, def int) (int, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("project-admin: %s %q must be a positive integer", name, raw)
	}
	return n, nil
}
