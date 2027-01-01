package main

import (
	"fmt"
	"strconv"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/application/webhook"
)

const (
	// Distinct from every other cmd/ process's default port.
	defaultHTTPAddr        = ":8108"
	defaultSecretNamespace = "paas-system"
	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name this process sends events
	// under: it acts on behalf of Application Service.
	defaultAuditSourceService = "application"
)

// config holds cmd/application-webhook's env-derived wiring. The Kubernetes
// connection follows the standard KUBECONFIG / in-cluster resolution.
type config struct {
	HTTPAddr string
	// SecretNamespace holds the per-Application webhook secrets
	// (webhook.SecretStore); it is a platform Namespace, never a tenant's.
	SecretNamespace string
	MaxBodyBytes    int64

	// MaxQueuedPerEnvironment mirrors BUILD_ADMIN_MAX_QUEUED_PER_ENV so the
	// webhook path obeys the same queue limit; zero keeps ADR-0083's 20.
	MaxQueuedPerEnvironment int

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit
	// recording off. When set, the Hydra variables are required.
	AuditWriterAddr    string
	AuditSourceService string
	HydraTokenURL      string
	HydraClientID      string
	HydraClientSecret  string

	// GitHubApp turns on /webhooks/github-app (ADR-0121); nil leaves it off.
	GitHubApp *githubAppConfig

	ShutdownTimeout time.Duration
}

// githubAppConfig is what the App webhook needs: the App's webhook secret as a
// SecretResolver reference (env:/file:), and the Namespace the GitHubInstallation
// objects are kept in (the same one application-admin writes).
type githubAppConfig struct {
	WebhookSecretRef       string
	InstallationsNamespace string
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:           envOr("APPLICATION_WEBHOOK_HTTP_ADDR", defaultHTTPAddr),
		SecretNamespace:    envOr("APPLICATION_WEBHOOK_SECRET_NAMESPACE", defaultSecretNamespace),
		MaxBodyBytes:       webhook.DefaultMaxBodyBytes,
		AuditWriterAddr:    getenv("APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR"),
		AuditSourceService: envOr("APPLICATION_WEBHOOK_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		HydraTokenURL:      getenv("APPLICATION_WEBHOOK_HYDRA_TOKEN_URL"),
		HydraClientID:      getenv("APPLICATION_WEBHOOK_HYDRA_CLIENT_ID"),
		HydraClientSecret:  getenv("APPLICATION_WEBHOOK_HYDRA_CLIENT_SECRET"),
		ShutdownTimeout:    defaultShutdownTimeout,
	}
	if raw := getenv("APPLICATION_WEBHOOK_MAX_BODY_BYTES"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("application-webhook: invalid APPLICATION_WEBHOOK_MAX_BODY_BYTES %q: must be a positive integer", raw)
		}
		cfg.MaxBodyBytes = n
	}
	if raw := getenv("APPLICATION_WEBHOOK_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("application-webhook: invalid APPLICATION_WEBHOOK_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		cfg.ShutdownTimeout = d
	}
	if raw := getenv("APPLICATION_WEBHOOK_MAX_QUEUED_PER_ENV"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("application-webhook: invalid APPLICATION_WEBHOOK_MAX_QUEUED_PER_ENV %q: must be a positive integer such as 20", raw)
		}
		cfg.MaxQueuedPerEnvironment = n
	}
	githubApp, err := loadGitHubAppConfig(getenv)
	if err != nil {
		return config{}, err
	}
	cfg.GitHubApp = githubApp
	if cfg.AuditWriterAddr != "" {
		if cfg.HydraTokenURL == "" || cfg.HydraClientID == "" || cfg.HydraClientSecret == "" {
			return config{}, fmt.Errorf("application-webhook: APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR is set, so APPLICATION_WEBHOOK_HYDRA_TOKEN_URL, _CLIENT_ID and _CLIENT_SECRET are required too")
		}
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("application-webhook: APPLICATION_WEBHOOK_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters", cfg.AuditSourceService)
		}
	}
	return cfg, nil
}

// loadGitHubAppConfig reads the optional App webhook settings; both are required
// together so a typo cannot silently turn the endpoint off.
func loadGitHubAppConfig(getenv func(string) string) (*githubAppConfig, error) {
	const (
		secretKey    = "APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF"
		namespaceKey = "APPLICATION_WEBHOOK_GITHUB_APP_NAMESPACE"
	)
	secretRef, namespace := getenv(secretKey), getenv(namespaceKey)
	switch {
	case secretRef == "" && namespace == "":
		return nil, nil
	case secretRef == "" || namespace == "":
		return nil, fmt.Errorf("application-webhook: %s and %s are required together", secretKey, namespaceKey)
	}
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return nil, fmt.Errorf("application-webhook: %s %q must be a Namespace name: %s", namespaceKey, namespace, errs[0])
	}
	return &githubAppConfig{WebhookSecretRef: secretRef, InstallationsNamespace: namespace}, nil
}
