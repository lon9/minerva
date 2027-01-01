package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/workspace"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs them all on one host).
	defaultHTTPAddr                = ":8132"
	defaultServiceOperatorHTTPAddr = ":8133"

	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name Workspace Service is registered under as a
	// trusted system service.
	defaultAuditSourceService = "workspace"
)

// config holds cmd/workspace-admin's env-derived wiring. The Kubernetes connection follows
// PLATFORM_KUBE_CLUSTERS_DIR and then the standard KUBECONFIG / in-cluster resolution.
type config struct {
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029) and must never sit behind
	// the public Traefik entrypoint.
	ServiceOperatorHTTPAddr string

	IAMPlatformAdminAddr string
	// ProjectAddr is Project Service's tenant API, used to find an Environment's workload cluster.
	ProjectAddr string

	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string
	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address, asked
	// whether the task_id of a create is an open Task; empty refuses a task_id.
	ProjectPlatformAdminAddr string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	AuditWriterAddr    string
	AuditSourceService string

	// Images are the platform's workspace images and the registry whose <project_id>/ repositories
	// a Project may also use. With neither, no workspace can be created.
	Images        workspace.Images
	MaxWorkspaces int

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("WORKSPACE_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("WORKSPACE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		IAMPlatformAdminAddr:     getenv("WORKSPACE_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		ProjectAddr:              getenv("WORKSPACE_ADMIN_PROJECT_ADDR"),
		ProjectPlatformAdminAddr: getenv("WORKSPACE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("WORKSPACE_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("WORKSPACE_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("WORKSPACE_ADMIN_HYDRA_CLIENT_SECRET"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("WORKSPACE_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		AuditWriterAddr:          getenv("WORKSPACE_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("WORKSPACE_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		Images: workspace.Images{
			Platform:     splitList(getenv("WORKSPACE_ADMIN_IMAGES")),
			RegistryHost: strings.ToLower(strings.TrimSpace(getenv("WORKSPACE_ADMIN_REGISTRY_HOST"))),
		},
		MaxWorkspaces: workspace.DefaultMaxWorkspaces,
	}

	var missing []string
	for _, name := range []string{
		"WORKSPACE_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "WORKSPACE_ADMIN_PROJECT_ADDR",
		"WORKSPACE_ADMIN_HYDRA_TOKEN_URL", "WORKSPACE_ADMIN_HYDRA_CLIENT_ID", "WORKSPACE_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("workspace-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}
	if strings.Contains(cfg.Images.RegistryHost, "/") {
		return config{}, fmt.Errorf("workspace-admin: WORKSPACE_ADMIN_REGISTRY_HOST %q must be a host or host:port", cfg.Images.RegistryHost)
	}

	// The writer refuses every event whose source_service is not a lowercase service name and
	// the sender resends refused batches, so a bad name would only surface as a growing queue.
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("workspace-admin: WORKSPACE_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	if raw := strings.TrimSpace(getenv("WORKSPACE_ADMIN_MAX_WORKSPACES")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("workspace-admin: invalid WORKSPACE_ADMIN_MAX_WORKSPACES %q: must be a positive integer", raw)
		}
		cfg.MaxWorkspaces = n
	}

	shutdownTimeout, err := env.PositiveDuration("WORKSPACE_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	if err != nil {
		return config{}, fmt.Errorf("workspace-admin: %w", err)
	}
	cfg.ShutdownTimeout = shutdownTimeout
	return cfg, nil
}

// splitList reads a comma or whitespace separated list.
func splitList(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
}
