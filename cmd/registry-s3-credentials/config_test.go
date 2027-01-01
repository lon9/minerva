package main

import (
	"strings"
	"testing"
	"time"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": "storage-admin.paas-storage.svc:8102",
		"REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL":             "http://hydra:4444/oauth2/token",
		"REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_ID":             "registry",
		"REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_SECRET":         "synthetic-secret",
	}
}

func TestLoadConfig_AppliesLoopbackDefaultsToAMinimalValidEnvironment(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(validEnv()))

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:8080" {
		t.Errorf("ListenAddr = %q, want 127.0.0.1:8080 (zot's AWS_CONTAINER_CREDENTIALS_FULL_URI)", cfg.ListenAddr)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %s, want 10s", cfg.ShutdownTimeout)
	}
}

func TestLoadConfig_RejectsAListenAddrThatIsNotLoopback(t *testing.T) {
	// The endpoint has no authorization (ADR-0093 Decision 4); anything but
	// loopback would hand the bucket's credentials to the network.
	for _, addr := range []string{":8080", "0.0.0.0:8080", "10.0.0.5:8080", "[::]:8080", "zot.registry.svc:8080", "127.0.0.1", "8080"} {
		t.Run(addr, func(t *testing.T) {
			// Arrange
			env := validEnv()
			env["REGISTRY_S3_CREDENTIALS_LISTEN_ADDR"] = addr

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			if err == nil {
				t.Fatalf("loadConfig accepted %q", addr)
			}
			if !strings.Contains(err.Error(), "REGISTRY_S3_CREDENTIALS_LISTEN_ADDR") {
				t.Errorf("error %q does not name the variable", err)
			}
		})
	}
}

func TestLoadConfig_AcceptsLoopbackListenAddrs(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:9000", "127.0.0.2:9000", "[::1]:9000"} {
		t.Run(addr, func(t *testing.T) {
			// Arrange
			env := validEnv()
			env["REGISTRY_S3_CREDENTIALS_LISTEN_ADDR"] = addr

			// Act
			cfg, err := loadConfig(envFrom(env))

			// Assert
			if err != nil {
				t.Fatalf("loadConfig: %v", err)
			}
			if cfg.ListenAddr != addr {
				t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, addr)
			}
		})
	}
}

func TestLoadConfig_FailsNamingEveryMissingRequiredVariable(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	if err == nil {
		t.Fatal("loadConfig accepted an empty environment")
	}
	for name := range validEnv() {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestLoadConfig_RejectsMalformedURLsAndDurations(t *testing.T) {
	cases := map[string]string{
		"REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR": "http://storage-admin:8102", // a gRPC target is host:port; a URL only fails at the first RPC
		"REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL":             "hydra",
		"REGISTRY_S3_CREDENTIALS_SHUTDOWN_TIMEOUT":            "soon",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := validEnv()
			env[name] = value

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("err = %v, want one naming %s", err, name)
			}
		})
	}
}
