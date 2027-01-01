package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	// Distinct from every other cmd/ process's default port.
	defaultHTTPAddr        = ":8117"
	defaultShutdownTimeout = 20 * time.Second
	// defaultJWTAudience is the gateway audience (ADR-0111): user, SA and
	// Workload Identity tokens all carry it.
	defaultJWTAudience = "minerva-gateway"
)

// config holds cmd/workload-auth's env-derived wiring.
type config struct {
	HTTPAddr string

	JWKSURL string
	// PlatformCAFile is set in a workload-only cluster, whose JWKS URL is the Platform's
	// workload entryPoint (pkg/platformtls).
	PlatformCAFile string
	JWTIssuer      string
	JWTAudience    string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		HTTPAddr:                 envOr("WORKLOAD_AUTH_HTTP_ADDR", defaultHTTPAddr),
		JWKSURL:                  getenv("WORKLOAD_AUTH_JWKS_URL"),
		PlatformCAFile:           getenv("WORKLOAD_AUTH_PLATFORM_CA_FILE"),
		JWTIssuer:                getenv("WORKLOAD_AUTH_JWT_ISSUER"),
		JWTAudience:              envOr("WORKLOAD_AUTH_JWT_AUDIENCE", defaultJWTAudience),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOr("WORKLOAD_AUTH_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),
		ShutdownTimeout:          defaultShutdownTimeout,
	}
	for _, name := range []string{"WORKLOAD_AUTH_JWKS_URL", "WORKLOAD_AUTH_JWT_ISSUER"} {
		if getenv(name) == "" {
			return config{}, fmt.Errorf("workload-auth: %s is required", name)
		}
	}
	if !strings.HasPrefix(cfg.JWKSURL, "http://") && !strings.HasPrefix(cfg.JWKSURL, "https://") {
		return config{}, fmt.Errorf("workload-auth: WORKLOAD_AUTH_JWKS_URL %q must be an http(s) URL", cfg.JWKSURL)
	}
	if v := getenv("WORKLOAD_AUTH_SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("workload-auth: WORKLOAD_AUTH_SHUTDOWN_TIMEOUT %q is not a positive duration", v)
		}
		cfg.ShutdownTimeout = d
	}
	return cfg, nil
}
