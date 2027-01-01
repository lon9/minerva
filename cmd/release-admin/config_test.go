package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// requiredEnv is every variable release-admin cannot start without.
func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"RELEASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:9100",
		"RELEASE_ADMIN_PROJECT_ADDR":            "http://localhost:8080",
		"RELEASE_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"RELEASE_ADMIN_HYDRA_CLIENT_ID":         "release",
		"RELEASE_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresTheProjectIAMAndHydraVariables(t *testing.T) {
	_, err := loadConfig(envFrom(map[string]string{}))

	require.Error(t, err)
	for _, name := range []string{
		"RELEASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "RELEASE_ADMIN_PROJECT_ADDR",
		"RELEASE_ADMIN_HYDRA_TOKEN_URL", "RELEASE_ADMIN_HYDRA_CLIENT_ID", "RELEASE_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		require.ErrorContains(t, err, name)
	}
}
func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8099", cfg.HTTPAddr)
	require.Equal(t, ":8100", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "release", cfg.AuditSourceService)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Empty(t, cfg.AuditWriterAddr, "audit recording is off unless configured")
}

func TestLoadConfig_AcceptsAuditWriterAndAddressOverrides(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"RELEASE_ADMIN_AUDIT_WRITER_ADDR":          "localhost:9096",
		"RELEASE_ADMIN_HTTP_ADDR":                  ":9000",
		"RELEASE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR": ":9001",
	})))

	require.NoError(t, err)
	require.Equal(t, "localhost:9096", cfg.AuditWriterAddr)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"RELEASE_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"})))
	require.NoError(t, err, "an unused audit setting must not block startup")

	_, err = loadConfig(envFrom(requiredEnv(map[string]string{
		"RELEASE_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name",
		"RELEASE_ADMIN_AUDIT_WRITER_ADDR":    "localhost:9096",
	})))
	require.ErrorContains(t, err, "RELEASE_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_ParsesShutdownTimeout(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"RELEASE_ADMIN_SHUTDOWN_TIMEOUT": "45s"})))
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)

	for _, raw := range []string{"soon", "-5s", "0s"} {
		_, err = loadConfig(envFrom(requiredEnv(map[string]string{"RELEASE_ADMIN_SHUTDOWN_TIMEOUT": raw})))
		require.ErrorContains(t, err, "RELEASE_ADMIN_SHUTDOWN_TIMEOUT", raw)
	}
}
