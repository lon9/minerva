package main

import (
	"os"
	"testing"
	"time"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("IAM_NODEAGENT_BACKEND_ADDR", "localhost:9090")
}

func TestLoadConfig_SucceedsWithRequiredVarSet(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.BackendAddr != "localhost:9090" {
		t.Errorf("BackendAddr = %q, want %q", cfg.BackendAddr, "localhost:9090")
	}
}

func TestLoadConfig_FailsFastOnMissingBackendAddr(t *testing.T) {
	os.Unsetenv("IAM_NODEAGENT_BACKEND_ADDR")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error for missing IAM_NODEAGENT_BACKEND_ADDR, got nil")
	}
}

func TestLoadConfig_DefaultsSocketPathCacheSizeAndTTL(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.SocketPath == "" {
		t.Error("SocketPath default is empty")
	}
	// design doc 15章 Phase 3: iam-nodeagent has no other HTTP listener (gRPC
	// only, over UDS), so /metrics needs its own dedicated address.
	if cfg.MetricsAddr == "" {
		t.Error("MetricsAddr default is empty")
	}
	// design doc 6.5: L1 cache is TTL 5s / LRU capacity 100k entries in
	// production; local dev should behave identically unless overridden.
	if cfg.CacheSize != 100_000 {
		t.Errorf("CacheSize default = %d, want 100000", cfg.CacheSize)
	}
	if cfg.CacheTTL != 5*time.Second {
		t.Errorf("CacheTTL default = %v, want 5s", cfg.CacheTTL)
	}
}

func TestLoadConfig_OverridesSocketPathCacheSizeAndTTLFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_NODEAGENT_SOCKET_PATH", "/tmp/custom-authz.sock")
	t.Setenv("IAM_NODEAGENT_CACHE_SIZE", "42")
	t.Setenv("IAM_NODEAGENT_CACHE_TTL", "10s")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.SocketPath != "/tmp/custom-authz.sock" {
		t.Errorf("SocketPath = %q, want %q", cfg.SocketPath, "/tmp/custom-authz.sock")
	}
	if cfg.CacheSize != 42 {
		t.Errorf("CacheSize = %d, want 42", cfg.CacheSize)
	}
	if cfg.CacheTTL != 10*time.Second {
		t.Errorf("CacheTTL = %v, want 10s", cfg.CacheTTL)
	}
}

func TestLoadConfig_OverridesMetricsAddrFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_NODEAGENT_METRICS_ADDR", ":9999")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.MetricsAddr != ":9999" {
		t.Errorf("MetricsAddr = %q, want %q", cfg.MetricsAddr, ":9999")
	}
}

func TestLoadConfig_FailsOnInvalidCacheSize(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_NODEAGENT_CACHE_SIZE", "not-a-number")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error for invalid IAM_NODEAGENT_CACHE_SIZE, got nil")
	}
}

func TestLoadConfig_FailsOnInvalidCacheTTL(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_NODEAGENT_CACHE_TTL", "not-a-duration")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error for invalid IAM_NODEAGENT_CACHE_TTL, got nil")
	}
}
