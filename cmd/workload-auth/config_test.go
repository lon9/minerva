package main

import (
	"testing"
	"time"
)

func envFrom(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig_requiresVerifierSettings(t *testing.T) {
	// Arrange
	env := envFrom(map[string]string{"WORKLOAD_AUTH_JWKS_URL": "http://hydra/jwks"})

	// Act
	_, err := loadConfig(env)

	// Assert
	if err == nil {
		t.Fatal("want an error naming the missing WORKLOAD_AUTH_JWT_ISSUER")
	}
}

func TestLoadConfig_defaultsAudienceToTheGatewayAndAppliesDefaults(t *testing.T) {
	// Arrange
	env := envFrom(map[string]string{
		"WORKLOAD_AUTH_JWKS_URL":   "http://hydra/jwks",
		"WORKLOAD_AUTH_JWT_ISSUER": "http://hydra",
	})

	// Act
	cfg, err := loadConfig(env)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.JWTAudience != "minerva-gateway" || cfg.HTTPAddr != ":8117" || cfg.ShutdownTimeout != 20*time.Second {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadConfig_rejectsANonHTTPJWKSURL(t *testing.T) {
	// Arrange
	env := envFrom(map[string]string{"WORKLOAD_AUTH_JWKS_URL": "hydra/jwks", "WORKLOAD_AUTH_JWT_ISSUER": "x"})

	// Act
	_, err := loadConfig(env)

	// Assert
	if err == nil {
		t.Fatal("want an error for a JWKS URL without http(s)")
	}
}

func TestLoadConfig_readsThePlatformCAFile(t *testing.T) {
	// Arrange
	env := envFrom(map[string]string{
		"WORKLOAD_AUTH_JWKS_URL": "https://hydra.example:8002/.well-known/jwks.json", "WORKLOAD_AUTH_JWT_ISSUER": "x",
		"WORKLOAD_AUTH_PLATFORM_CA_FILE": "/etc/minerva/platform-ca/ca.crt",
	})

	// Act
	cfg, err := loadConfig(env)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PlatformCAFile != "/etc/minerva/platform-ca/ca.crt" {
		t.Errorf("PlatformCAFile = %q", cfg.PlatformCAFile)
	}
}
