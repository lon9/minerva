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
	// them all on one host).
	defaultHTTPAddr                = ":8125"
	defaultServiceOperatorHTTPAddr = ":8126"

	defaultShutdownTimeout = 20 * time.Second
	// defaultDatabaseConns sizes the pool for AI Service's low-frequency
	// credential CRUD.
	defaultDatabaseConns = 5

	// defaultAuditSourceService is the service_name AI Service is registered
	// under as a trusted system service; audit-writer compares it exactly.
	defaultAuditSourceService = "ai"
	// defaultInternalProjectID is the seeded internal Project (ADR-0025), the
	// platform scope that ORGANIZATION and OPERATOR credential events are
	// recorded under.
	defaultInternalProjectID = "00000000-0000-0000-0000-000000000000"
)

// config holds cmd/ai-admin's env-derived wiring.
type config struct {
	DatabaseURL      string
	DatabaseMaxConns int32

	// HTTPAddr serves AiService and AiOperatorService behind Traefik; which
	// of the two a request can reach is decided by the Traefik routers.
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029), which
	// is guarded by platform status claims alone: it must never sit behind
	// the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// SecretEncryptionKeys (AI_ADMIN_SECRET_ENCRYPTION_KEY_REF) is the
	// secretbox key spec "<id>=<secret ref>[,...]" that seals the API keys;
	// the first entry is the active key.
	SecretEncryptionKeys string

	// AllowInsecureEndpoints is the development exception to the base_url
	// policy (http and internal addresses, e.g. a local Ollama). Off in
	// production.
	AllowInsecureEndpoints bool

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate AI Service's
	// own trusted ServiceAccount for the calls to the two platform services.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string
	// OrganizationPlatformAdminAddr resolves a caller's Organization role
	// (ORGANIZATION credentials are owner-only); ProjectPlatformAdminAddr
	// resolves a Project's Organization (GetEffectiveAiCredential).
	OrganizationPlatformAdminAddr string
	ProjectPlatformAdminAddr      string

	// AuditWriterAddr (AI_ADMIN_AUDIT_WRITER_ADDR) is audit-writer's gRPC
	// address; empty turns audit recording off. AuditSourceService is the
	// source_service sent. InternalProjectID scopes events that have no
	// tenant project.
	AuditWriterAddr    string
	AuditSourceService string
	InternalProjectID  string

	// GatewayURL (AI_ADMIN_GATEWAY_URL) is the public gateway host (host:port)
	// the AI features call with the caller's own token: their tools and the
	// manifest validation. Empty leaves AnalyzeFailure, Chat and
	// DesignArchitecture unimplemented.
	GatewayURL string

	// ValkeyAddr, ValkeyUsername and ValkeyPassword (AI_ADMIN_VALKEY_*) reach
	// the Valkey that keeps run results (ADR-0159), as ai's own ACL user
	// (ADR-0158). The address is required with GatewayURL.
	ValkeyAddr     string
	ValkeyUsername string
	ValkeyPassword string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		DatabaseURL:                   getenv("AI_ADMIN_DATABASE_URL"),
		HTTPAddr:                      envOr("AI_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:       envOr("AI_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		AuthzNodeAgentSocketPath:      envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:             envOr("AI_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		SecretEncryptionKeys:          getenv("AI_ADMIN_SECRET_ENCRYPTION_KEY_REF"),
		HydraTokenURL:                 getenv("AI_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:                 getenv("AI_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:             getenv("AI_ADMIN_HYDRA_CLIENT_SECRET"),
		OrganizationPlatformAdminAddr: getenv("AI_ADMIN_ORGANIZATION_PLATFORM_ADDR"),
		ProjectPlatformAdminAddr:      getenv("AI_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		GatewayURL:                    getenv("AI_ADMIN_GATEWAY_URL"),
		ValkeyAddr:                    getenv("AI_ADMIN_VALKEY_ADDR"),
		ValkeyUsername:                getenv("AI_ADMIN_VALKEY_USERNAME"),
		ValkeyPassword:                getenv("AI_ADMIN_VALKEY_PASSWORD"),
		AuditWriterAddr:               getenv("AI_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:            envOr("AI_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		InternalProjectID:             envOr("AI_ADMIN_INTERNAL_PROJECT_ID", defaultInternalProjectID),
	}
	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("ai-admin: AI_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
	}

	var missing []string
	for _, name := range []string{
		"AI_ADMIN_DATABASE_URL", "AI_ADMIN_SECRET_ENCRYPTION_KEY_REF",
		"AI_ADMIN_HYDRA_TOKEN_URL", "AI_ADMIN_HYDRA_CLIENT_ID", "AI_ADMIN_HYDRA_CLIENT_SECRET",
		"AI_ADMIN_ORGANIZATION_PLATFORM_ADDR", "AI_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if cfg.GatewayURL != "" && cfg.ValkeyAddr == "" {
		missing = append(missing, "AI_ADMIN_VALKEY_ADDR")
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("ai-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if raw := getenv("AI_ADMIN_ALLOW_INSECURE_ENDPOINTS"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return config{}, fmt.Errorf("ai-admin: invalid AI_ADMIN_ALLOW_INSECURE_ENDPOINTS %q: must be true or false", raw)
		}
		cfg.AllowInsecureEndpoints = v
	}

	conns := defaultDatabaseConns
	if raw := getenv("AI_ADMIN_DATABASE_MAX_CONNS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("ai-admin: invalid AI_ADMIN_DATABASE_MAX_CONNS %q: must be a positive integer", raw)
		}
		conns = n
	}
	cfg.DatabaseMaxConns = int32(conns)

	shutdownTimeout, err := env.PositiveDuration("AI_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	if err != nil {
		return config{}, fmt.Errorf("ai-admin: %w", err)
	}
	cfg.ShutdownTimeout = shutdownTimeout
	return cfg, nil
}
