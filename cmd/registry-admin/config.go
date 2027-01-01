package main

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/registry"
)

const (

	// Distinct from every other cmd/ process's default port (8080-8102 taken).
	defaultHTTPAddr                = ":8103"
	defaultServiceOperatorHTTPAddr = ":8104"
	defaultAPIHTTPAddr             = ":8105"

	defaultTokenIssuer     = "registry-admin"
	defaultShutdownTimeout = 20 * time.Second

	// defaultAuditSourceService is the service_name registry-admin is
	// registered under as a trusted system service.
	defaultAuditSourceService = "registry"
)

// config holds cmd/registry-admin's env-derived wiring.
type config struct {
	// HTTPAddr serves the Docker token endpoint (GET /token). It is reached by
	// docker clients and zot through Traefik, with no JWT ForwardAuth: the
	// endpoint authenticates the Basic credentials itself (design 5章).
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029): only
	// Project Service and IAM should reach it, so it must never sit behind the
	// public Traefik entrypoint.
	ServiceOperatorHTTPAddr string
	// APIHTTPAddr serves RegistryService (repository/tag list and delete). Unlike
	// HTTPAddr it sits behind Traefik's JWT ForwardAuth, which supplies the caller
	// identity, so the two must stay on separate listeners.
	APIHTTPAddr string
	// ZotURL is zot's in-cluster address; registry-admin calls its Registry v2
	// API with tokens it signs itself.
	ZotURL string

	// TokenService/TokenRealm must equal zot's http.auth.bearer `service` and
	// `realm`. TokenIssuer is the `iss` claim.
	TokenService string
	TokenRealm   string
	TokenIssuer  string
	// IAMPlatformAdminAddr turns on the kubelet pull path (ADR-0132): the
	// credential provider presents a Pod's ServiceAccount token, which IAM's
	// ResolveProjectAgent verifies. It needs the Hydra client below, because
	// the RPC is callable by trusted system services only.
	IAMPlatformAdminAddr string
	TokenTTL             time.Duration
	// SigningKeyPath is the PEM EC (P-256) private key, mounted from a K8s
	// Secret. Its certificate is zot's bearer `cert` (design 4章).
	SigningKeyPath string

	// HydraPublicURL is where ServiceAccount client credentials are exchanged.
	HydraPublicURL string
	// JWKSURL/JWTIssuer/JWTAudience configure the verifier for Minerva access
	// tokens (the same trio every Bearer-verifying service takes; JWTAudience
	// is the gateway audience).
	JWKSURL     string
	JWTIssuer   string
	JWTAudience string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate registry-admin
	// as its own trusted ServiceAccount toward audit-writer. They are required
	// exactly when AuditWriterAddr is set. AuditSourceService is compared
	// exactly by the writer with the registered service_name.
	HydraTokenURL      string
	HydraClientID      string
	HydraClientSecret  string
	AuditWriterAddr    string
	AuditSourceService string

	// StoragePlatformAdminAddr is StoragePlatformAdminService's internal
	// endpoint. When set, registry-admin creates zot's blob bucket at startup
	// (ADR-0092), authenticated with the same Hydra client as the audit sender.
	StoragePlatformAdminAddr string

	// ApplicationPlatformAddr is ApplicationPlatformService's internal endpoint.
	// When set, DeleteTag and DeleteRepository ask it whether a running Release
	// uses the image and refuse if so; unset leaves deletes unchecked. Needs the
	// Hydra client (the RPC is for trusted services only).
	ApplicationPlatformAddr string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("REGISTRY_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("REGISTRY_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		APIHTTPAddr:              envOr("REGISTRY_ADMIN_API_HTTP_ADDR", defaultAPIHTTPAddr),
		ZotURL:                   getenv("REGISTRY_ADMIN_ZOT_URL"),
		TokenService:             getenv("REGISTRY_ADMIN_TOKEN_SERVICE"),
		TokenRealm:               getenv("REGISTRY_ADMIN_TOKEN_REALM"),
		TokenIssuer:              envOr("REGISTRY_ADMIN_TOKEN_ISSUER", defaultTokenIssuer),
		IAMPlatformAdminAddr:     getenv("REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR"),
		SigningKeyPath:           getenv("REGISTRY_ADMIN_SIGNING_KEY_PATH"),
		HydraPublicURL:           getenv("REGISTRY_ADMIN_HYDRA_PUBLIC_URL"),
		JWKSURL:                  getenv("REGISTRY_ADMIN_JWKS_URL"),
		JWTIssuer:                getenv("REGISTRY_ADMIN_JWT_ISSUER"),
		JWTAudience:              getenv("REGISTRY_ADMIN_JWT_AUDIENCE"),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("REGISTRY_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		HydraTokenURL:            getenv("REGISTRY_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("REGISTRY_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"),
		AuditWriterAddr:          getenv("REGISTRY_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),

		StoragePlatformAdminAddr: getenv("REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR"),
		ApplicationPlatformAddr:  getenv("REGISTRY_ADMIN_APPLICATION_PLATFORM_ADDR"),
	}

	if err := requireVariables(getenv, "",
		"REGISTRY_ADMIN_TOKEN_SERVICE", "REGISTRY_ADMIN_TOKEN_REALM", "REGISTRY_ADMIN_SIGNING_KEY_PATH",
		"REGISTRY_ADMIN_HYDRA_PUBLIC_URL", "REGISTRY_ADMIN_JWKS_URL", "REGISTRY_ADMIN_JWT_ISSUER", "REGISTRY_ADMIN_JWT_AUDIENCE",
		"REGISTRY_ADMIN_ZOT_URL",
	); err != nil {
		return config{}, err
	}

	for name, value := range map[string]string{
		"REGISTRY_ADMIN_TOKEN_REALM":      cfg.TokenRealm,
		"REGISTRY_ADMIN_HYDRA_PUBLIC_URL": cfg.HydraPublicURL,
		"REGISTRY_ADMIN_JWKS_URL":         cfg.JWKSURL,
		"REGISTRY_ADMIN_ZOT_URL":          cfg.ZotURL,
	} {
		if err := requireHTTPURL(name, value); err != nil {
			return config{}, err
		}
	}

	var err error
	if cfg.TokenTTL, err = parseDuration(getenv, "REGISTRY_ADMIN_TOKEN_TTL", registry.DefaultTokenTTL); err != nil {
		return config{}, err
	}
	if cfg.TokenTTL > registry.MaxTokenTTL {
		return config{}, fmt.Errorf("registry-admin: REGISTRY_ADMIN_TOKEN_TTL %s exceeds the %s ceiling: a docker token cannot be revoked", cfg.TokenTTL, registry.MaxTokenTTL)
	}
	if cfg.ShutdownTimeout, err = parseDuration(getenv, "REGISTRY_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, err
	}

	if cfg.IAMPlatformAdminAddr != "" {
		if err := requireVariables(getenv, "REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR is set, so ",
			"REGISTRY_ADMIN_HYDRA_TOKEN_URL", "REGISTRY_ADMIN_HYDRA_CLIENT_ID", "REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"); err != nil {
			return config{}, err
		}
	}

	if cfg.StoragePlatformAdminAddr != "" {
		if err := requireVariables(getenv, "REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR is set, so ",
			"REGISTRY_ADMIN_HYDRA_TOKEN_URL", "REGISTRY_ADMIN_HYDRA_CLIENT_ID", "REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"); err != nil {
			return config{}, err
		}
	}

	if cfg.ApplicationPlatformAddr != "" {
		if err := requireVariables(getenv, "REGISTRY_ADMIN_APPLICATION_PLATFORM_ADDR is set, so ",
			"REGISTRY_ADMIN_HYDRA_TOKEN_URL", "REGISTRY_ADMIN_HYDRA_CLIENT_ID", "REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"); err != nil {
			return config{}, err
		}
	}

	if cfg.AuditWriterAddr != "" {
		if err := requireVariables(getenv, "REGISTRY_ADMIN_AUDIT_WRITER_ADDR is set, so ",
			"REGISTRY_ADMIN_HYDRA_TOKEN_URL", "REGISTRY_ADMIN_HYDRA_CLIENT_ID", "REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"); err != nil {
			return config{}, err
		}
		// The writer refuses every event whose source_service is not a lowercase
		// service name and the sender resends refused batches, so a bad name
		// would only surface as a growing queue. Fail at startup.
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("registry-admin: REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen", cfg.AuditSourceService)
		}
	}
	return cfg, nil
}

func parseDuration(getenv func(string) string, name string, def time.Duration) (time.Duration, error) {
	raw := getenv(name)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("registry-admin: invalid %s %q: must be a positive duration such as 5m", name, raw)
	}
	return d, nil
}

// requireVariables fails naming every unset variable; reason prefixes the
// message when the requirement is conditional.
func requireVariables(getenv func(string) string, reason string, names ...string) error {
	var missing []string
	for _, name := range names {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if reason != "" {
		return fmt.Errorf("registry-admin: %sthese env vars are required too: %s", reason, strings.Join(missing, ", "))
	}
	return fmt.Errorf("registry-admin: missing required env vars: %s", strings.Join(missing, ", "))
}

// requireHTTPURL fails fast on a value that is not an absolute http(s) URL: a
// typo would otherwise surface only as every login failing at runtime.
func requireHTTPURL(name, value string) error {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("registry-admin: %s %q must be an absolute http(s) URL", name, value)
	}
	return nil
}
