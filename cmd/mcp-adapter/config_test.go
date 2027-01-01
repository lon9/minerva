package main

import (
	"os"
	"testing"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	vars := map[string]string{
		"MCP_ADAPTER_SELF_URL":                "https://mcp.minerva.example/",
		"MCP_ADAPTER_CONTROL_PLANE_ENDPOINT":  "gateway.minerva.example:443",
		"MCP_ADAPTER_JWKS_URL":                "http://hydra:4444/.well-known/jwks.json",
		"MCP_ADAPTER_JWT_ISSUER":              "http://hydra:4444/",
		"MCP_ADAPTER_OPERATOR_SELF_URL":       "https://mcp-operator.minerva.internal/",
		"MCP_ADAPTER_PLATFORM_ADMIN_ENDPOINT": "platform-admin.minerva.internal:443",
	}
	for k, v := range vars {
		t.Setenv(k, v)
	}
}

func TestLoadConfig_SucceedsWithAllRequiredVarsSet(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.SelfURL != "https://mcp.minerva.example/" {
		t.Errorf("SelfURL = %q", cfg.SelfURL)
	}
	if cfg.ControlPlaneEndpoint != "gateway.minerva.example:443" {
		t.Errorf("ControlPlaneEndpoint = %q", cfg.ControlPlaneEndpoint)
	}
	if cfg.JWKSURL != "http://hydra:4444/.well-known/jwks.json" {
		t.Errorf("JWKSURL = %q", cfg.JWKSURL)
	}
	if cfg.JWTIssuer != "http://hydra:4444/" {
		t.Errorf("JWTIssuer = %q", cfg.JWTIssuer)
	}
	if cfg.PlatformAdminEndpoint != "platform-admin.minerva.internal:443" {
		t.Errorf("PlatformAdminEndpoint = %q", cfg.PlatformAdminEndpoint)
	}
}

func TestLoadConfig_DefaultsListenAddr(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ListenAddr == "" {
		t.Error("ListenAddr default is empty")
	}
}

func TestLoadConfig_OverridesListenAddrFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("MCP_ADAPTER_LISTEN_ADDR", ":9443")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ListenAddr != ":9443" {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, ":9443")
	}
}

// TestLoadConfig_DefaultsOperatorListenAddr guards ADR-0036: the
// Operator-facing listener (internal-only Traefik entryPoint) needs its own
// address, separate from the Tenant-facing ListenAddr.
func TestLoadConfig_DefaultsOperatorListenAddr(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.OperatorListenAddr == "" {
		t.Error("OperatorListenAddr default is empty")
	}
	if cfg.OperatorListenAddr == cfg.ListenAddr {
		t.Errorf("OperatorListenAddr (%q) must differ from ListenAddr (%q)", cfg.OperatorListenAddr, cfg.ListenAddr)
	}
}

func TestLoadConfig_OverridesOperatorListenAddrFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("MCP_ADAPTER_OPERATOR_LISTEN_ADDR", ":9444")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.OperatorListenAddr != ":9444" {
		t.Errorf("OperatorListenAddr = %q, want %q", cfg.OperatorListenAddr, ":9444")
	}
}

func TestLoadConfig_ReadsOperatorSelfURL(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.OperatorSelfURL != "https://mcp-operator.minerva.internal/" {
		t.Errorf("OperatorSelfURL = %q", cfg.OperatorSelfURL)
	}
}

func TestLoadConfig_FailsFastOnMissingRequiredVar(t *testing.T) {
	tests := []string{
		"MCP_ADAPTER_SELF_URL",
		"MCP_ADAPTER_CONTROL_PLANE_ENDPOINT",
		"MCP_ADAPTER_JWKS_URL",
		"MCP_ADAPTER_JWT_ISSUER",
		"MCP_ADAPTER_OPERATOR_SELF_URL",
		"MCP_ADAPTER_PLATFORM_ADMIN_ENDPOINT",
	}
	for _, missing := range tests {
		t.Run(missing, func(t *testing.T) {
			setRequiredEnv(t)
			os.Unsetenv(missing)

			_, err := loadConfig()
			if err == nil {
				t.Fatalf("expected an error for missing %s, got nil", missing)
			}
		})
	}
}

func TestLoadConfig_MetricsAddrDefaultsToItsOwnPortAndIsOverridable(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	def, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	t.Setenv("MCP_ADAPTER_METRICS_ADDR", ":9999")
	custom, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	// Assert: a listener of its own, so /metrics is never on a listener Traefik routes.
	if def.MetricsAddr != ":8445" {
		t.Errorf("MetricsAddr default = %q, want :8445", def.MetricsAddr)
	}
	if custom.MetricsAddr != ":9999" {
		t.Errorf("MetricsAddr = %q, want the MCP_ADAPTER_METRICS_ADDR override", custom.MetricsAddr)
	}
	if def.MetricsAddr == def.ListenAddr || def.MetricsAddr == def.OperatorListenAddr {
		t.Errorf("MetricsAddr %q collides with a tenant or operator listener", def.MetricsAddr)
	}
}
