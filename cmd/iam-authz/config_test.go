package main

import (
	"os"
	"testing"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	vars := map[string]string{
		"IAM_AUTHZ_DATABASE_URL": "postgres://u:p@localhost:5432/iam",
		"IAM_AUTHZ_VALKEY_ADDR":  "localhost:6379",
		"IAM_AUTHZ_JWKS_URL":     "http://hydra:4444/.well-known/jwks.json",
		"IAM_AUTHZ_JWT_ISSUER":   "http://hydra:4444/",
		"IAM_AUTHZ_JWT_AUDIENCE": "minerva",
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
	if cfg.DatabaseURL != "postgres://u:p@localhost:5432/iam" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.JWKSURL != "http://hydra:4444/.well-known/jwks.json" {
		t.Errorf("JWKSURL = %q", cfg.JWKSURL)
	}
}

func TestLoadConfig_DefaultsListenAddresses(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.GRPCAddr == "" {
		t.Error("GRPCAddr default is empty")
	}
	if cfg.HTTPAddr == "" {
		t.Error("HTTPAddr default is empty")
	}
	if cfg.GRPCAddr == cfg.HTTPAddr {
		t.Errorf("GRPCAddr and HTTPAddr default to the same address %q, want distinct ports", cfg.GRPCAddr)
	}
}

func TestLoadConfig_FailsFastOnMissingRequiredVar(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("IAM_AUTHZ_JWT_ISSUER")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error for missing IAM_AUTHZ_JWT_ISSUER, got nil")
	}
}

// TestLoadConfig_DefaultsConnectionPoolSizes guards the 2026-09-09
// resource-minimization decision to stop relying on pgxpool's library
// default (which scales with GOMAXPROCS rather than this service's actual
// concurrency needs) and instead declare an explicit, tuned ceiling.
// ValkeyPipelineMultiplex's default is 0 (ADR-0032) - unlike go-redis's
// PoolSize, 0 is the intentional low-resource default, not an unset/invalid
// sentinel.
func TestLoadConfig_DefaultsConnectionPoolSizes(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseMaxConns <= 0 {
		t.Errorf("DatabaseMaxConns = %d, want > 0", cfg.DatabaseMaxConns)
	}
	if cfg.ValkeyPipelineMultiplex != 0 {
		t.Errorf("ValkeyPipelineMultiplex = %d, want 0", cfg.ValkeyPipelineMultiplex)
	}
}

func TestLoadConfig_OverridesConnectionPoolSizesFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_AUTHZ_DATABASE_MAX_CONNS", "7")
	t.Setenv("IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX", "3")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseMaxConns != 7 {
		t.Errorf("DatabaseMaxConns = %d, want 7", cfg.DatabaseMaxConns)
	}
	if cfg.ValkeyPipelineMultiplex != 3 {
		t.Errorf("ValkeyPipelineMultiplex = %d, want 3", cfg.ValkeyPipelineMultiplex)
	}
}

// TestLoadConfig_PprofDisabledByDefault guards the 2026-09-26 perf-testing
// decision that /debug/pprof/ must be opt-in, not exposed by default, since
// it reveals runtime internals.
func TestLoadConfig_PprofDisabledByDefault(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.PprofEnabled {
		t.Error("PprofEnabled = true, want false by default")
	}
}

func TestLoadConfig_PprofEnabledFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_AUTHZ_PPROF_ENABLED", "true")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if !cfg.PprofEnabled {
		t.Error("PprofEnabled = false, want true")
	}
}

func TestLoadConfig_FailsFastOnInvalidPprofEnabled(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_AUTHZ_PPROF_ENABLED", "not-a-bool")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error for invalid IAM_AUTHZ_PPROF_ENABLED, got nil")
	}
}

func TestLoadConfig_FailsFastOnInvalidConnectionPoolSizes(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"non-numeric max conns", map[string]string{"IAM_AUTHZ_DATABASE_MAX_CONNS": "not-a-number"}},
		{"zero max conns", map[string]string{"IAM_AUTHZ_DATABASE_MAX_CONNS": "0"}},
		{"non-numeric pipeline multiplex", map[string]string{"IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX": "not-a-number"}},
		{"negative pipeline multiplex", map[string]string{"IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX": "-1"}},
		{"out-of-range pipeline multiplex", map[string]string{"IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX": "9"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			if _, err := loadConfig(); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestLoadConfig_DefaultsMCPRateLimits(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()

	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MCPRateLimitPerMinute != 300 || cfg.MCPRateLimitPerHour != 3000 {
		t.Errorf("limits = %d/min %d/h, want 300/min 3000/h", cfg.MCPRateLimitPerMinute, cfg.MCPRateLimitPerHour)
	}
}

func TestLoadConfig_ZeroTurnsAnMCPRateLimitOff(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_AUTHZ_MCP_RATE_LIMIT_PER_MINUTE", "0")
	t.Setenv("IAM_AUTHZ_MCP_RATE_LIMIT_PER_HOUR", "12")

	cfg, err := loadConfig()

	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MCPRateLimitPerMinute != 0 || cfg.MCPRateLimitPerHour != 12 {
		t.Errorf("limits = %d/min %d/h, want 0/min 12/h", cfg.MCPRateLimitPerMinute, cfg.MCPRateLimitPerHour)
	}
}

func TestLoadConfig_MCPUserRateLimits(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MCPUserRateLimitPerMinute != 900 || cfg.MCPUserRateLimitPerHour != 9000 {
		t.Errorf("defaults = %d/min %d/h, want 900/min 9000/h", cfg.MCPUserRateLimitPerMinute, cfg.MCPUserRateLimitPerHour)
	}

	t.Setenv("IAM_AUTHZ_MCP_USER_RATE_LIMIT_PER_MINUTE", "0")
	t.Setenv("IAM_AUTHZ_MCP_USER_RATE_LIMIT_PER_HOUR", "12")
	cfg, err = loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MCPUserRateLimitPerMinute != 0 || cfg.MCPUserRateLimitPerHour != 12 {
		t.Errorf("limits = %d/min %d/h, want 0/min 12/h", cfg.MCPUserRateLimitPerMinute, cfg.MCPUserRateLimitPerHour)
	}
}
