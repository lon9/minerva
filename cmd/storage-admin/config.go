package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/storage"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8100 and 9095-9097 are taken.
	defaultHTTPAddr                = ":8101"
	defaultServiceOperatorHTTPAddr = ":8102"

	defaultShutdownTimeout = 20 * time.Second

	defaultMaxBucketsPerProject = storage.DefaultMaxBuckets

	// defaultAuditSourceService is the service_name Storage Service is
	// registered under as a trusted system service.
	defaultAuditSourceService = "storage"

	defaultLockNamespace = "storage"
)

// config holds cmd/storage-admin's env-derived wiring. The Kubernetes
// connection is not configured here: it follows the standard KUBECONFIG /
// in-cluster resolution (controller-runtime's GetConfig).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// Project Service and IAM should reach it, so this listener must never sit
	// behind the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address, asked
	// whether the Task of a create is open (ADR-0157). Empty refuses a task_id.
	ProjectPlatformAdminAddr string
	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Storage
	// Service as its own trusted ServiceAccount (Client Credentials Grant).
	// They are required exactly when AuditWriterAddr is set.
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

	// NotificationWorkerAddr is notification-worker's gRPC address; empty
	// turns notification publishing off. NotificationSourceService mirrors
	// AuditSourceService (same registered service_name).
	NotificationWorkerAddr    string
	NotificationSourceService string

	// MaxBucketsPerProject is the bucket-count limit written into each new
	// project Namespace's ResourceQuota (ADR-0072).
	MaxBucketsPerProject int

	// LockNamespace is where the Leases that serialize lifecycle changes across replicas
	// live; storage-admin's own Namespace.
	LockNamespace string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                  envOr("STORAGE_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:   envOr("STORAGE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		ProjectPlatformAdminAddr:  getenv("STORAGE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:             getenv("STORAGE_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:             getenv("STORAGE_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:         getenv("STORAGE_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath:  envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:         envOr("STORAGE_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:           getenv("STORAGE_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:        envOr("STORAGE_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		NotificationWorkerAddr:    getenv("STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR"),
		NotificationSourceService: envOr("STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultAuditSourceService),
		LockNamespace:             envOr("STORAGE_ADMIN_LOCK_NAMESPACE", defaultLockNamespace),
	}

	if cfg.AuditWriterAddr != "" {
		if err := requireHydraVariables(getenv, "STORAGE_ADMIN_AUDIT_WRITER_ADDR"); err != nil {
			return config{}, err
		}
		// The writer refuses every event whose source_service is not a lowercase
		// service name and the sender resends refused batches, so a bad name would
		// only surface as a growing queue. Fail at startup.
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("storage-admin: STORAGE_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
		}
	}

	if cfg.NotificationWorkerAddr != "" {
		if err := requireHydraVariables(getenv, "STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR"); err != nil {
			return config{}, err
		}
		// Like the audit writer, the worker refuses a bad source_service and the
		// sender resends refused batches: fail at startup, not as a growing queue.
		if !platformevents.ValidSourceService(cfg.NotificationSourceService) {
			return config{}, fmt.Errorf("storage-admin: STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
		}
	}

	timeout := defaultShutdownTimeout
	if raw := getenv("STORAGE_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("storage-admin: invalid STORAGE_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout

	cfg.MaxBucketsPerProject = defaultMaxBucketsPerProject
	if raw := getenv("STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("storage-admin: invalid STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT %q: must be a positive integer", raw)
		}
		cfg.MaxBucketsPerProject = n
	}
	return cfg, nil
}

// requireHydraVariables fails unless every Hydra client variable is set;
// trigger names the setting that needs them (audit and notification sending
// both dial their worker as the same trusted ServiceAccount).
func requireHydraVariables(getenv func(string) string, trigger string) error {
	var missing []string
	for _, name := range []string{"STORAGE_ADMIN_HYDRA_TOKEN_URL", "STORAGE_ADMIN_HYDRA_CLIENT_ID", "STORAGE_ADMIN_HYDRA_CLIENT_SECRET"} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("storage-admin: %s is set, so these env vars are required too: %s", trigger, strings.Join(missing, ", "))
	}
	return nil
}
