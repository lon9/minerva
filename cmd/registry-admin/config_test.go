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
		"REGISTRY_ADMIN_TOKEN_SERVICE":    "registry.example.test",
		"REGISTRY_ADMIN_TOKEN_REALM":      "https://registry.example.test/token",
		"REGISTRY_ADMIN_SIGNING_KEY_PATH": "/etc/registry/signing.key",
		"REGISTRY_ADMIN_HYDRA_PUBLIC_URL": "http://hydra:4444",
		"REGISTRY_ADMIN_JWKS_URL":         "http://hydra:4444/.well-known/jwks.json",
		"REGISTRY_ADMIN_JWT_ISSUER":       "http://hydra:4444/",
		"REGISTRY_ADMIN_JWT_AUDIENCE":     "minerva-gateway",
		"REGISTRY_ADMIN_ZOT_URL":          "http://zot.registry.svc:5000",
	}
}

func TestLoadConfigAppliesDefaultsToAMinimalValidEnvironment(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(validEnv()))

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HTTPAddr != ":8103" || cfg.ServiceOperatorHTTPAddr != ":8104" || cfg.APIHTTPAddr != ":8105" {
		t.Fatalf("addrs = %q/%q/%q, want :8103/:8104/:8105", cfg.HTTPAddr, cfg.ServiceOperatorHTTPAddr, cfg.APIHTTPAddr)
	}
	if cfg.ZotURL != "http://zot.registry.svc:5000" {
		t.Fatalf("ZotURL = %q", cfg.ZotURL)
	}
	if cfg.TokenTTL != 5*time.Minute || cfg.TokenIssuer != "registry-admin" {
		t.Fatalf("ttl/issuer = %v/%q", cfg.TokenTTL, cfg.TokenIssuer)
	}
	if cfg.AuthzNodeAgentSocketPath == "" || cfg.AuthzFallbackAddr == "" || cfg.ShutdownTimeout <= 0 {
		t.Fatalf("authz/shutdown defaults missing: %+v", cfg)
	}
	if cfg.AuditWriterAddr != "" {
		t.Fatalf("audit must default to off, got %q", cfg.AuditWriterAddr)
	}
}

func TestLoadConfigRequiresEachMandatoryVariable(t *testing.T) {
	for name := range validEnv() {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := validEnv()
			delete(env, name)

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("err = %v, want it to name %s", err, name)
			}
		})
	}
}

func TestLoadConfigRejectsInvalidTokenTTL(t *testing.T) {
	for _, raw := range []string{"abc", "0s", "-1m", "1h"} {
		t.Run(raw, func(t *testing.T) {
			// Arrange
			env := validEnv()
			env["REGISTRY_ADMIN_TOKEN_TTL"] = raw

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			if err == nil || !strings.Contains(err.Error(), "REGISTRY_ADMIN_TOKEN_TTL") {
				t.Fatalf("err = %v, want TTL error", err)
			}
		})
	}
}

func TestLoadConfigAcceptsCustomTokenTTLAndAddrs(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_TOKEN_TTL"] = "2m"
	env["REGISTRY_ADMIN_HTTP_ADDR"] = ":9000"

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	if err != nil || cfg.TokenTTL != 2*time.Minute || cfg.HTTPAddr != ":9000" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
}

func TestLoadConfigRequiresHydraClientVariablesWhenAuditIsOn(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_AUDIT_WRITER_ADDR"] = "audit-writer:9096"

	// Act
	_, err := loadConfig(envFrom(env))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "REGISTRY_ADMIN_HYDRA_CLIENT_ID") {
		t.Fatalf("err = %v, want missing Hydra client vars", err)
	}
}

func TestLoadConfigRejectsBadAuditSourceService(t *testing.T) {
	// Arrange: the writer refuses a bad source_service and senders resend
	// refused batches, so it must fail at startup.
	env := validEnv()
	env["REGISTRY_ADMIN_AUDIT_WRITER_ADDR"] = "audit-writer:9096"
	env["REGISTRY_ADMIN_HYDRA_TOKEN_URL"] = "http://hydra:4444/oauth2/token"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_ID"] = "c"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"] = "s"
	env["REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE"] = "Registry_Admin"

	// Act
	_, err := loadConfig(envFrom(env))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE") {
		t.Fatalf("err = %v, want source service error", err)
	}
}

func TestLoadConfigRejectsMalformedURLs(t *testing.T) {
	for _, name := range []string{"REGISTRY_ADMIN_HYDRA_PUBLIC_URL", "REGISTRY_ADMIN_JWKS_URL", "REGISTRY_ADMIN_TOKEN_REALM", "REGISTRY_ADMIN_ZOT_URL"} {
		for _, bad := range []string{"hydra:4444", "ftp://hydra", "not a url"} {
			t.Run(name+"="+bad, func(t *testing.T) {
				// Arrange
				env := validEnv()
				env[name] = bad

				// Act
				_, err := loadConfig(envFrom(env))

				// Assert
				if err == nil || !strings.Contains(err.Error(), name) {
					t.Fatalf("err = %v, want it to name %s", err, name)
				}
			})
		}
	}
}

func TestLoadConfigProjectAgentPullDefaultsToOff(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(validEnv()))

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.IAMPlatformAdminAddr != "" {
		t.Fatalf("IAMPlatformAdminAddr = %q, want empty (the kubelet pull path is opt-in)", cfg.IAMPlatformAdminAddr)
	}
}

func TestLoadConfigProjectAgentPullNeedsTheHydraClient(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR"] = "http://iam-admin:8083"

	// Act
	_, errNoHydra := loadConfig(envFrom(env))
	env["REGISTRY_ADMIN_HYDRA_TOKEN_URL"] = "http://hydra/oauth2/token"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_ID"] = "registry-admin"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"] = "s"
	cfg, errOK := loadConfig(envFrom(env))

	// Assert
	if errNoHydra == nil {
		t.Fatal("want an error without the Hydra client")
	}
	if errOK != nil || cfg.IAMPlatformAdminAddr != "http://iam-admin:8083" {
		t.Fatalf("cfg = %+v, err = %v", cfg, errOK)
	}
}

func TestLoadConfigStoragePlatformAdminDefaultsToOff(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(validEnv()))

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.StoragePlatformAdminAddr != "" {
		t.Fatalf("StoragePlatformAdminAddr = %q, want empty (bucket creation is opt-in)", cfg.StoragePlatformAdminAddr)
	}
}

func TestLoadConfigRequiresHydraClientVariablesWhenStoragePlatformAdminIsOn(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR"] = "storage-operator.internal:8001"

	// Act
	_, err := loadConfig(envFrom(env))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "REGISTRY_ADMIN_HYDRA_CLIENT_ID") {
		t.Fatalf("err = %v, want it to name the missing Hydra client variables", err)
	}
}

func TestLoadConfigAcceptsStoragePlatformAdminWithHydraClient(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR"] = "storage-operator.internal:8001"
	env["REGISTRY_ADMIN_HYDRA_TOKEN_URL"] = "http://hydra:4444/oauth2/token"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_ID"] = "registry"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"] = "s3cret"

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.StoragePlatformAdminAddr != "storage-operator.internal:8001" {
		t.Fatalf("StoragePlatformAdminAddr = %q", cfg.StoragePlatformAdminAddr)
	}
}

func TestLoadConfigRequiresHydraClientVariablesWhenTheApplicationLookupIsOn(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_APPLICATION_PLATFORM_ADDR"] = "traefik-internal.traefik.svc:8001"

	// Act
	_, err := loadConfig(envFrom(env))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "REGISTRY_ADMIN_HYDRA_CLIENT_ID") {
		t.Fatalf("err = %v, want it to name the missing Hydra client variables", err)
	}
}

func TestLoadConfigReadsTheApplicationPlatformAddress(t *testing.T) {
	// Arrange
	env := validEnv()
	env["REGISTRY_ADMIN_APPLICATION_PLATFORM_ADDR"] = "traefik-internal.traefik.svc:8001"
	env["REGISTRY_ADMIN_HYDRA_TOKEN_URL"] = "http://hydra:4444/oauth2/token"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_ID"] = "registry"
	env["REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"] = "s3cret"

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ApplicationPlatformAddr != "traefik-internal.traefik.svc:8001" {
		t.Fatalf("ApplicationPlatformAddr = %q", cfg.ApplicationPlatformAddr)
	}
}
