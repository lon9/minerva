package main

import (
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host): 8080-8094 and 9095-9097 are taken.
	defaultHTTPAddr                = ":8095"
	defaultServiceOperatorHTTPAddr = ":8096"

	defaultShutdownTimeout = 20 * time.Second

	defaultOrphanReportInterval = time.Hour

	// defaultAuditSourceService is the service_name Application Service is
	// registered under as a trusted system service.
	defaultAuditSourceService = "application"
)

// config holds cmd/application-admin's env-derived wiring. The Kubernetes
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

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Application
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

	// AppsBaseDomain is PLATFORM_APPS_BASE_DOMAIN, the domain under which every
	// Application's default hostname lives (ADR-0080). Shared with the
	// Orchestrator, which publishes the route.
	AppsBaseDomain string

	// VolumeRWXEnabled is true when PLATFORM_VOLUME_RWX_STORAGE_CLASS is set: the same variable the
	// Orchestrator reads to provision ReadWriteMany Volumes. When it is empty CreateVolume refuses
	// READ_WRITE_MANY (ADR-0176).
	VolumeRWXEnabled bool

	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address
	// (project-admin's internal listener), used by the orphan report
	// (ADR-0082). Empty turns the report off.
	ProjectPlatformAdminAddr string
	OrphanReportInterval     time.Duration

	// WebhookSecretNamespace is the platform Namespace holding the per-Application
	// webhook secrets that application-webhook reads (ADR-0084). Empty turns
	// RotateWebhookSecret off, so Git-push Builds cannot be set up.
	WebhookSecretNamespace string

	// GitHubApp registers the platform's GitHub App (ADR-0121); nil leaves it off.
	GitHubApp *githubAppConfig

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("APPLICATION_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("APPLICATION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("APPLICATION_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("APPLICATION_ADMIN_PROJECT_ADDR"),
		HydraTokenURL:            getenv("APPLICATION_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("APPLICATION_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("APPLICATION_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("APPLICATION_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AppsBaseDomain:           getenv("PLATFORM_APPS_BASE_DOMAIN"),
		VolumeRWXEnabled:         getenv("PLATFORM_VOLUME_RWX_STORAGE_CLASS") != "",
		ProjectPlatformAdminAddr: getenv("APPLICATION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		AuditWriterAddr:          getenv("APPLICATION_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
	}

	var missing []string
	for _, name := range []string{
		"APPLICATION_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "APPLICATION_ADMIN_PROJECT_ADDR",
		"APPLICATION_ADMIN_HYDRA_TOKEN_URL", "APPLICATION_ADMIN_HYDRA_CLIENT_ID", "APPLICATION_ADMIN_HYDRA_CLIENT_SECRET",
		"PLATFORM_APPS_BASE_DOMAIN",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("application-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if errs := validation.IsDNS1123Subdomain(cfg.AppsBaseDomain); len(errs) > 0 {
		return config{}, fmt.Errorf("application-admin: PLATFORM_APPS_BASE_DOMAIN %q must be a bare DNS name: %s", cfg.AppsBaseDomain, errs[0])
	}

	// The writer refuses every event whose source_service is not a lowercase
	// service name and the sender resends refused batches, so a bad name would
	// only surface as a growing queue. Fail at startup, but only when audit is on.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("application-admin: APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	cfg.OrphanReportInterval = defaultOrphanReportInterval
	if raw := getenv("APPLICATION_ADMIN_ORPHAN_REPORT_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("application-admin: invalid APPLICATION_ADMIN_ORPHAN_REPORT_INTERVAL %q: must be a positive duration such as 1h", raw)
		}
		cfg.OrphanReportInterval = d
	}

	cfg.WebhookSecretNamespace = getenv("APPLICATION_ADMIN_WEBHOOK_SECRET_NAMESPACE")

	githubApp, err := loadGitHubAppConfig(getenv)
	if err != nil {
		return config{}, err
	}
	cfg.GitHubApp = githubApp

	timeout := defaultShutdownTimeout
	if raw := getenv("APPLICATION_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("application-admin: invalid APPLICATION_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout
	return cfg, nil
}
