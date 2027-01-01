package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/build"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8096 and 9095-9097 are taken.
	defaultHTTPAddr                = ":8097"
	defaultServiceOperatorHTTPAddr = ":8098"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Build Service is
	// registered under as a trusted system service.
	defaultAuditSourceService = "build"
)

// config holds cmd/build-admin's env-derived wiring. The Kubernetes connection
// is not configured here: it follows the standard KUBECONFIG / in-cluster
// resolution (controller-runtime's GetConfig).
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// Project Service and IAM should reach it, so this listener must never sit
	// behind the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Build Service
	// as its own trusted ServiceAccount (Client Credentials Grant) for every
	// outgoing call; all are required.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// IAMPlatformAdminAddr is IamPlatformAdminService's address, used to
	// self-grant the registry publisher, tagCleaner and environment reader
	// roles when a project enables Build Service.
	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API address, used for
	// GetEnvironment to find an Environment's workload cluster (ADR-0097).
	ProjectAddr string

	// StoragePlatformAdminAddr and LogsS3Endpoint turn on GetBuildLogs: the first
	// is StoragePlatformAdminService (for read credentials to Build's system log
	// bucket, ADR-0092), the second the S3 endpoint holding it. Both or neither.
	StoragePlatformAdminAddr string
	LogsS3Endpoint           string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit
	// recording off. AuditSourceService is the source_service sent, compared
	// exactly by the writer with the registered service_name.
	AuditWriterAddr    string
	AuditSourceService string

	ShutdownTimeout time.Duration

	// MaxBuildTimeout caps Build.spec.timeoutSeconds; zero keeps ADR-0083's
	// 60 minutes. build-controller enforces the same bound (BUILD_CONTROLLER_TIMEOUT_MAX).
	MaxBuildTimeout time.Duration

	// MaxQueuedPerEnvironment caps queued plus running Builds per Environment;
	// zero keeps ADR-0083's 20.
	MaxQueuedPerEnvironment int

	// AllowedImageRegistries is the ADR-0088 allow-list for existing_image
	// sources: the platform's own registry (BUILD_ADMIN_REGISTRY_HOST) first,
	// then PLATFORM_ALLOWED_IMAGE_REGISTRIES. Empty rejects every image source.
	AllowedImageRegistries []string
	// OwnRegistryHost is the platform registry (BUILD_ADMIN_REGISTRY_HOST). An
	// existing_image on it must live under the caller's own project.
	OwnRegistryHost string
}

// validateLogRetrieval enforces the all-or-nothing pair that enables
// GetBuildLogs, so a typo cannot silently leave logs unreadable.
func validateLogRetrieval(cfg config) error {
	if cfg.StoragePlatformAdminAddr == "" && cfg.LogsS3Endpoint == "" {
		return nil
	}
	if cfg.StoragePlatformAdminAddr == "" || cfg.LogsS3Endpoint == "" {
		return fmt.Errorf("build-admin: BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR and BUILD_ADMIN_LOGS_S3_ENDPOINT must be set together")
	}
	if u, err := url.Parse(cfg.LogsS3Endpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("build-admin: BUILD_ADMIN_LOGS_S3_ENDPOINT %q must be an http(s) URL", cfg.LogsS3Endpoint)
	}
	return nil
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("BUILD_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("BUILD_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		HydraTokenURL:            getenv("BUILD_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("BUILD_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("BUILD_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("BUILD_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		IAMPlatformAdminAddr:     getenv("BUILD_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("BUILD_ADMIN_PROJECT_ADDR"),
		StoragePlatformAdminAddr: getenv("BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR"),
		LogsS3Endpoint:           getenv("BUILD_ADMIN_LOGS_S3_ENDPOINT"),
		AuditWriterAddr:          getenv("BUILD_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("BUILD_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
	}

	var missing []string
	for _, name := range []string{
		"BUILD_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "BUILD_ADMIN_PROJECT_ADDR",
		"BUILD_ADMIN_HYDRA_TOKEN_URL", "BUILD_ADMIN_HYDRA_CLIENT_ID", "BUILD_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("build-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}
	if err := validateLogRetrieval(cfg); err != nil {
		return config{}, err
	}
	if cfg.AuditWriterAddr != "" {
		// The writer refuses every event whose source_service is not a lowercase
		// service name and the sender resends refused batches, so a bad name would
		// only surface as a growing queue. Fail at startup.
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("build-admin: BUILD_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
		}
	}

	timeout := defaultShutdownTimeout
	if raw := getenv("BUILD_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("build-admin: invalid BUILD_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout
	if raw := getenv("BUILD_ADMIN_TIMEOUT_MAX"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("build-admin: invalid BUILD_ADMIN_TIMEOUT_MAX %q: must be a positive duration such as 60m", raw)
		}
		cfg.MaxBuildTimeout = d
	}
	if raw := getenv("BUILD_ADMIN_MAX_QUEUED_PER_ENV"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("build-admin: invalid BUILD_ADMIN_MAX_QUEUED_PER_ENV %q: must be a positive integer such as 20", raw)
		}
		cfg.MaxQueuedPerEnvironment = n
	}
	registries, err := loadAllowedImageRegistries(getenv)
	if err != nil {
		return config{}, err
	}
	cfg.AllowedImageRegistries = registries
	if own := strings.TrimSpace(getenv("BUILD_ADMIN_REGISTRY_HOST")); own != "" {
		// loadAllowedImageRegistries already rejected a malformed value.
		cfg.OwnRegistryHost = strings.ToLower(own)
	}
	return cfg, nil
}

// loadAllowedImageRegistries merges the own registry with the operator's list,
// dropping blanks and duplicates while keeping order.
func loadAllowedImageRegistries(getenv func(string) string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(envName, raw string) error {
		host, err := build.NormalizeRegistryHost(raw)
		if err != nil {
			return fmt.Errorf("build-admin: invalid %s entry %q: %w", envName, raw, err)
		}
		if !seen[host] {
			seen[host] = true
			out = append(out, host)
		}
		return nil
	}
	if own := strings.TrimSpace(getenv("BUILD_ADMIN_REGISTRY_HOST")); own != "" {
		if err := add("BUILD_ADMIN_REGISTRY_HOST", own); err != nil {
			return nil, err
		}
	}
	for raw := range strings.SplitSeq(getenv("PLATFORM_ALLOWED_IMAGE_REGISTRIES"), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if err := add("PLATFORM_ALLOWED_IMAGE_REGISTRIES", raw); err != nil {
			return nil, err
		}
	}
	return out, nil
}
