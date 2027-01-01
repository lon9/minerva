package main

import (
	"maps"
	"strings"
	"testing"
	"time"
)

const testDatabaseURL = "postgres://notification:notification@localhost:5432/notification?sslmode=disable"

// setEnv sets notification-worker's env vars for one test, clearing
// everything else the config reads so the host environment cannot leak in.
func setEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	base := map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL":               "",
		"NOTIFICATION_WORKER_DATABASE_MAX_CONNS":         "",
		"NOTIFICATION_WORKER_JWKS_URL":                   "",
		"NOTIFICATION_WORKER_JWT_ISSUER":                 "",
		"NOTIFICATION_WORKER_JWT_AUDIENCE":               "",
		"NOTIFICATION_WORKER_GRPC_ADDR":                  "",
		"NOTIFICATION_WORKER_METRICS_ADDR":               "",
		"NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE":    "",
		"NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT":           "",
		"NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR":    "",
		"NOTIFICATION_WORKER_IAM_ADMIN_ADDR":             "",
		"NOTIFICATION_WORKER_SERVICE_OPERATOR_HTTP_ADDR": "",
		"NOTIFICATION_WORKER_HYDRA_TOKEN_URL":            "",
		"NOTIFICATION_WORKER_HYDRA_CLIENT_ID":            "",
		"NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET":        "",
		"NOTIFICATION_WORKER_AUTHZ_FALLBACK_ADDR":        "",
		"IAM_NODEAGENT_SOCKET_PATH":                      "",
		"NOTIFICATION_WORKER_PPROF_ENABLED":              "",
	}
	maps.Copy(base, overrides)
	for k, v := range base {
		t.Setenv(k, v)
	}
}

const (
	testJWKSURL   = "http://localhost:4444/.well-known/jwks.json"
	testJWTIssuer = "http://localhost:4444/"
)

func TestLoadConfigAppliesDefaults(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":     testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":   testJWTIssuer,
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		DatabaseURL:             testDatabaseURL,
		DatabaseMaxConns:        5,
		JWKSURL:                 testJWKSURL,
		JWTIssuer:               testJWTIssuer,
		JWTAudience:             "minerva-notification-ingest",
		GRPCAddr:                ":9097",
		MetricsAddr:             ":8090",
		ServiceOperatorHTTPAddr: ":8092",
		GRPCMaxConnectionAge:    5 * time.Minute,
		// 20s drain + 5s observability flush must fit Kubernetes' default 30s
		// terminationGracePeriodSeconds.
		ShutdownTimeout: 20 * time.Second,
		Retention:       90 * 24 * time.Hour,
		// Fan-out is off (IAMPlatformAdminAddr unset), but the authz dial
		// defaults still apply unconditionally, matching
		// cmd/project-admin's identical defaults.
		AuthzNodeAgentSocketPath: "/tmp/minerva-iam-authz.sock",
		AuthzFallbackAddr:        "localhost:9095",
		// Off by default: it reveals runtime internals, so it is opt-in only
		// for a local load-test session (2026-09-26 perf-testing decision).
		PprofEnabled: false,
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigReadsOverrides(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL":            testDatabaseURL,
		"NOTIFICATION_WORKER_DATABASE_MAX_CONNS":      "9",
		"NOTIFICATION_WORKER_JWKS_URL":                testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":              testJWTIssuer,
		"NOTIFICATION_WORKER_JWT_AUDIENCE":            "notification-ingest-staging",
		"NOTIFICATION_WORKER_GRPC_ADDR":               ":19097",
		"NOTIFICATION_WORKER_METRICS_ADDR":            ":18090",
		"NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE": "1m",
		"NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT":        "10s",
		"NOTIFICATION_WORKER_PPROF_ENABLED":           "true",
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		DatabaseURL:              testDatabaseURL,
		DatabaseMaxConns:         9,
		JWKSURL:                  testJWKSURL,
		JWTIssuer:                testJWTIssuer,
		JWTAudience:              "notification-ingest-staging",
		GRPCAddr:                 ":19097",
		MetricsAddr:              ":18090",
		ServiceOperatorHTTPAddr:  ":8092",
		GRPCMaxConnectionAge:     time.Minute,
		ShutdownTimeout:          10 * time.Second,
		Retention:                90 * 24 * time.Hour,
		AuthzNodeAgentSocketPath: "/tmp/minerva-iam-authz.sock",
		AuthzFallbackAddr:        "localhost:9095",
		PprofEnabled:             true,
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigRejectsAnInvalidPprofEnabledValue(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL":  testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":      testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":    testJWTIssuer,
		"NOTIFICATION_WORKER_PPROF_ENABLED": "sure",
	})

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_PPROF_ENABLED") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_PPROF_ENABLED", err)
	}
}

func TestLoadConfigRequiresDatabaseURL(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_JWKS_URL":   testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER": testJWTIssuer,
	})

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_DATABASE_URL") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_DATABASE_URL", err)
	}
}

func TestLoadConfigRequiresJWKSURL(t *testing.T) {
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": testDatabaseURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":   testJWTIssuer,
	})
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_JWKS_URL") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_JWKS_URL", err)
	}
}

func TestLoadConfigRequiresJWTIssuer(t *testing.T) {
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":     testJWKSURL,
	})
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_JWT_ISSUER") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_JWT_ISSUER", err)
	}
}

func TestLoadConfigRefusesToDisableTheAudienceCheck(t *testing.T) {
	// tokenverify treats an empty audience as "do not check", which would let
	// a gateway-audience token through, so a blank value is refused rather
	// than silently trimmed into "no check" (mirrors cmd/audit-writer).
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":     testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":   testJWTIssuer,
		"NOTIFICATION_WORKER_JWT_AUDIENCE": "  ",
	})
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_JWT_AUDIENCE") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_JWT_AUDIENCE", err)
	}
}

func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		env   string
		value string
	}{
		{"retention zero", "NOTIFICATION_WORKER_RETENTION", "0s"},
		{"retention not a duration", "NOTIFICATION_WORKER_RETENTION", "90d"},
		{"max conns zero", "NOTIFICATION_WORKER_DATABASE_MAX_CONNS", "0"},
		{"max conns not a number", "NOTIFICATION_WORKER_DATABASE_MAX_CONNS", "many"},
		{"grpc max connection age not a duration", "NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE", "forever"},
		{"grpc max connection age zero", "NOTIFICATION_WORKER_GRPC_MAX_CONNECTION_AGE", "0s"},
		{"shutdown timeout not a duration", "NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT", "later"},
		{"shutdown timeout zero", "NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT", "0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			setEnv(t, map[string]string{
				"NOTIFICATION_WORKER_DATABASE_URL": testDatabaseURL,
				"NOTIFICATION_WORKER_JWKS_URL":     testJWKSURL,
				"NOTIFICATION_WORKER_JWT_ISSUER":   testJWTIssuer,
				tt.env:                             tt.value,
			})

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.env) {
				t.Fatalf("err = %v, want it to name %s", err, tt.env)
			}
		})
	}
}

func TestLoadConfigRequiresHydraCredentialsWhenFanOutIsConfigured(t *testing.T) {
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL":            testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":                testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":              testJWTIssuer,
		"NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR": "localhost:8001",
	})
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_HYDRA_CLIENT_ID") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_HYDRA_CLIENT_ID", err)
	}
}

func TestLoadConfigRequiresIAMAdminAddrWhenFanOutIsConfigured(t *testing.T) {
	// Arrange: fan-out now needs the tenant IamAdminService address too
	// (ListRoleBindings/ListGroupMembers moved off the IamPlatformAdminService
	// bypass), not just IAMPlatformAdminAddr/Hydra credentials.
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL":            testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":                testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":              testJWTIssuer,
		"NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR": "localhost:8001",
		"NOTIFICATION_WORKER_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"NOTIFICATION_WORKER_HYDRA_CLIENT_ID":         "notification-worker",
		"NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET":     "secret",
	})
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_IAM_ADMIN_ADDR") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_WORKER_IAM_ADMIN_ADDR", err)
	}
}

func TestLoadConfigAllowsFanOutOffWithNoHydraCredentials(t *testing.T) {
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": testDatabaseURL,
		"NOTIFICATION_WORKER_JWKS_URL":     testJWKSURL,
		"NOTIFICATION_WORKER_JWT_ISSUER":   testJWTIssuer,
	})
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.IAMPlatformAdminAddr != "" {
		t.Fatalf("IAMPlatformAdminAddr = %q, want empty", cfg.IAMPlatformAdminAddr)
	}
}

func TestLoadConfigErrorsNeverEchoCredentials(t *testing.T) {
	// Arrange: an invalid value alongside a URL carrying a password.
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL":       "postgres://notification:pgs3cret@localhost:5432/notification",
		"NOTIFICATION_WORKER_DATABASE_MAX_CONNS": "0",
	})

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig succeeded with an invalid value")
	}
	if strings.Contains(err.Error(), "pgs3cret") {
		t.Fatalf("error leaks a credential: %v", err)
	}
}
