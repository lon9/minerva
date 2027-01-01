package main

import (
	"fmt"
	"net"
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
	// them all on one host).
	defaultHTTPAddr                = ":8115"
	defaultServiceOperatorHTTPAddr = ":8116"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Function Service is
	// registered under as a trusted system service.
	defaultAuditSourceService = "function"
)

// config holds cmd/function-admin's env-derived wiring. The Kubernetes
// connection is not configured here: it follows PLATFORM_KUBE_CLUSTERS_DIR and then
// the standard KUBECONFIG / in-cluster resolution (pkg/kubeclient).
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
	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address
	// (project-admin's internal listener), used to reserve Function quota
	// (ADR-0097). Empty turns the quota off.
	ProjectPlatformAdminAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate Function Service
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

	// RegistryHost is the platform registry (FUNCTION_ADMIN_REGISTRY_HOST). Set,
	// it turns DeployFunction on and is the only registry an existing-image source
	// may name (and then only under the caller's own project). Empty leaves
	// DeployFunction UNIMPLEMENTED.
	RegistryHost string

	// InvokeAddr is the host:port of Traefik's "apps" entrypoint as reachable
	// from function-admin (FUNCTION_ADMIN_INVOKE_ADDR). Set, it turns
	// InvokeFunction on (ADR-0113); empty leaves it FAILED_PRECONDITION.
	InvokeAddr string
	// InvokeCAFile is a PEM bundle added to the trust roots for that endpoint's
	// certificate (dev's self-signed one). Verification is never disabled.
	InvokeCAFile string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("FUNCTION_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("FUNCTION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("FUNCTION_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("FUNCTION_ADMIN_PROJECT_ADDR"),
		ProjectPlatformAdminAddr: getenv("FUNCTION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("FUNCTION_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("FUNCTION_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("FUNCTION_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("FUNCTION_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("FUNCTION_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("FUNCTION_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
	}

	var missing []string
	for _, name := range []string{
		"FUNCTION_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "FUNCTION_ADMIN_PROJECT_ADDR",
		"FUNCTION_ADMIN_HYDRA_TOKEN_URL", "FUNCTION_ADMIN_HYDRA_CLIENT_ID", "FUNCTION_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("function-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	// The writer refuses every event whose source_service is not a lowercase
	// service name and the sender resends refused batches, so a bad name would
	// only surface as a growing queue. Fail at startup, but only when audit is on.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("function-admin: FUNCTION_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	if raw := strings.TrimSpace(getenv("FUNCTION_ADMIN_REGISTRY_HOST")); raw != "" {
		host, err := build.NormalizeRegistryHost(raw)
		if err != nil {
			return config{}, fmt.Errorf("function-admin: invalid FUNCTION_ADMIN_REGISTRY_HOST %q: %w", raw, err)
		}
		cfg.RegistryHost = host
	}

	if addr := strings.TrimSpace(getenv("FUNCTION_ADMIN_INVOKE_ADDR")); addr != "" {
		if host, port, err := net.SplitHostPort(addr); err != nil || host == "" || !validPort(port) {
			return config{}, fmt.Errorf("function-admin: invalid FUNCTION_ADMIN_INVOKE_ADDR %q: want host:port", addr)
		}
		cfg.InvokeAddr = addr
	}
	cfg.InvokeCAFile = strings.TrimSpace(getenv("FUNCTION_ADMIN_INVOKE_CA_FILE"))
	if cfg.InvokeCAFile != "" && cfg.InvokeAddr == "" {
		return config{}, fmt.Errorf("function-admin: FUNCTION_ADMIN_INVOKE_CA_FILE needs FUNCTION_ADMIN_INVOKE_ADDR")
	}

	timeout := defaultShutdownTimeout
	if raw := getenv("FUNCTION_ADMIN_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("function-admin: invalid FUNCTION_ADMIN_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 30s", raw)
		}
		timeout = d
	}
	cfg.ShutdownTimeout = timeout
	return cfg, nil
}

func validPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && n <= 65535
}
