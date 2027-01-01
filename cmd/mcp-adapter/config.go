package main

import (
	"fmt"
	"os"

	"github.com/lon9/minerva/pkg/envconfig"
)

// config holds cmd/mcp-adapter's env-derived wiring (ADR-0034): where this
// process itself is externally reachable (for the RFC 9728 Protected
// Resource Metadata it serves and the WWW-Authenticate it returns on a
// failed verification), the Control Plane Gateway endpoint it dials
// per-connection *paas.Client instances against, and the JWKS/issuer its
// Bearer-token verifier needs to check tokens Hydra issues (the audience is
// fixed: mcpaccess.Audience)
// (mirrors cmd/iam-authz/config.go's convention).
type config struct {
	// ListenAddr is the local address this process's HTTP server binds.
	ListenAddr string
	// SelfURL is this MCP Adapter deployment's own externally-reachable
	// URL (e.g. behind Traefik). Used as the RFC 9728 "resource" value and
	// to build the "/.well-known/oauth-protected-resource" URL advertised
	// in a 401's WWW-Authenticate header.
	SelfURL string
	// ControlPlaneEndpoint is the Gateway host:port paas.WithEndpoint
	// dials for every per-connection *paas.Client (same value CLI profiles
	// store, cli/pkg/cmdutil.Factory).
	ControlPlaneEndpoint string
	JWKSURL              string
	JWTIssuer            string
	// OperatorListenAddr is the second listener's local bind address
	// (ADR-0036): Tenant+Operator tools (protomcp.AudienceOperator),
	// reachable only via deploy/helm/traefik/dynamic/mcp-adapter-operator-routers.yml's
	// internal-only entryPoint - mirrors cmd/iam-admin's
	// PlatformHTTPAddr/IamPlatformAdminService split (ADR-0022).
	OperatorListenAddr string
	// OperatorSelfURL is the Operator listener's own externally-reachable
	// URL, distinct from SelfURL because it is a different OAuth 2.1
	// resource (RFC 9728) reachable through a different network boundary.
	OperatorSelfURL string
	// PlatformAdminEndpoint is the host:port newMux's Operator listener
	// dials IamPlatformAdminService RPCs (e.g. WhoAmI) against, separately
	// from ControlPlaneEndpoint: that service is reachable only through
	// Traefik's internal-only entryPoint
	// (deploy/helm/traefik/dynamic/platform-admin-routers.yml, ADR-0022), never through
	// the public Gateway ControlPlaneEndpoint points at - dialing it there
	// 404s. Only ever used for the Operator listener (protomcp.AudienceOperator);
	// the Tenant listener never registers an IamPlatformAdminService tool.
	PlatformAdminEndpoint string
	// MetricsAddr is the third listener's bind address: /metrics only, on a port of its
	// own so it is never on a listener Traefik routes (the tenant one is public). Prometheus
	// reaches it by Pod annotation (deploy/helm/prometheus annotated-pods job).
	MetricsAddr string
}

func loadConfig() (config, error) {
	cfg := config{
		ListenAddr:            envOrDefault("MCP_ADAPTER_LISTEN_ADDR", ":8443"),
		SelfURL:               os.Getenv("MCP_ADAPTER_SELF_URL"),
		ControlPlaneEndpoint:  os.Getenv("MCP_ADAPTER_CONTROL_PLANE_ENDPOINT"),
		JWKSURL:               os.Getenv("MCP_ADAPTER_JWKS_URL"),
		JWTIssuer:             os.Getenv("MCP_ADAPTER_JWT_ISSUER"),
		OperatorListenAddr:    envOrDefault("MCP_ADAPTER_OPERATOR_LISTEN_ADDR", ":8444"),
		OperatorSelfURL:       os.Getenv("MCP_ADAPTER_OPERATOR_SELF_URL"),
		PlatformAdminEndpoint: os.Getenv("MCP_ADAPTER_PLATFORM_ADMIN_ENDPOINT"),
		MetricsAddr:           envOrDefault("MCP_ADAPTER_METRICS_ADDR", ":8445"),
	}

	var missing []string
	for name, v := range map[string]string{
		"MCP_ADAPTER_SELF_URL":                cfg.SelfURL,
		"MCP_ADAPTER_CONTROL_PLANE_ENDPOINT":  cfg.ControlPlaneEndpoint,
		"MCP_ADAPTER_JWKS_URL":                cfg.JWKSURL,
		"MCP_ADAPTER_JWT_ISSUER":              cfg.JWTIssuer,
		"MCP_ADAPTER_OPERATOR_SELF_URL":       cfg.OperatorSelfURL,
		"MCP_ADAPTER_PLATFORM_ADMIN_ENDPOINT": cfg.PlatformAdminEndpoint,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("mcp-adapter: missing required env vars: %v", missing)
	}

	return cfg, nil
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}
