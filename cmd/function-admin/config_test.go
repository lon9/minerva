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

// requiredEnv is every variable function-admin cannot start without.
func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"FUNCTION_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:9100",
		"FUNCTION_ADMIN_PROJECT_ADDR":            "http://localhost:8080",
		"FUNCTION_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"FUNCTION_ADMIN_HYDRA_CLIENT_ID":         "function",
		"FUNCTION_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresTheProjectIAMAndHydraVariables(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.Error(t, err)
	for _, name := range []string{
		"FUNCTION_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "FUNCTION_ADMIN_PROJECT_ADDR",
		"FUNCTION_ADMIN_HYDRA_TOKEN_URL", "FUNCTION_ADMIN_HYDRA_CLIENT_ID", "FUNCTION_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8115", cfg.HTTPAddr)
	require.Equal(t, ":8116", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "function", cfg.AuditSourceService)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Empty(t, cfg.AuditWriterAddr, "audit recording is off unless configured")
	require.Empty(t, cfg.ProjectPlatformAdminAddr, "quota is off unless configured")
	require.Empty(t, cfg.RegistryHost, "DeployFunction is off unless a registry is configured")
}

func TestLoadConfig_NormalizesTheRegistryHost(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_REGISTRY_HOST": " Registry.Test:5000 "})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "registry.test:5000", cfg.RegistryHost)
}

func TestLoadConfig_RejectsAMalformedRegistryHost(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_REGISTRY_HOST": "https://registry.test/x"})))

	// Assert
	require.ErrorContains(t, err, "FUNCTION_ADMIN_REGISTRY_HOST")
}

func TestLoadConfig_InvokeIsOffUnlessAnAddressIsConfigured(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.InvokeAddr)
	require.Empty(t, cfg.InvokeCAFile)
}

func TestLoadConfig_AcceptsTheInvokeEndpointAndItsCA(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"FUNCTION_ADMIN_INVOKE_ADDR": "traefik.traefik.svc:443", "FUNCTION_ADMIN_INVOKE_CA_FILE": "/etc/ca.pem",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "traefik.traefik.svc:443", cfg.InvokeAddr)
	require.Equal(t, "/etc/ca.pem", cfg.InvokeCAFile)
}

func TestLoadConfig_RejectsAnInvokeAddressWithoutAPort(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_INVOKE_ADDR": "https://traefik.traefik.svc"})))

	// Assert
	require.ErrorContains(t, err, "FUNCTION_ADMIN_INVOKE_ADDR")
}

func TestLoadConfig_RejectsAnInvokeCAWithoutAnInvokeAddress(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_INVOKE_CA_FILE": "/etc/ca.pem"})))

	// Assert
	require.ErrorContains(t, err, "FUNCTION_ADMIN_INVOKE_CA_FILE")
}

func TestLoadConfig_AcceptsOptionalAddressOverrides(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"FUNCTION_ADMIN_AUDIT_WRITER_ADDR":           "localhost:9096",
		"FUNCTION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "localhost:8002",
		"FUNCTION_ADMIN_HTTP_ADDR":                   ":9000",
		"FUNCTION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR":  ":9001",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "localhost:9096", cfg.AuditWriterAddr)
	require.Equal(t, "localhost:8002", cfg.ProjectPlatformAdminAddr)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Act & Assert: an unused audit setting must not block startup.
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"})))
	require.NoError(t, err)

	_, err = loadConfig(envFrom(requiredEnv(map[string]string{
		"FUNCTION_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name",
		"FUNCTION_ADMIN_AUDIT_WRITER_ADDR":    "localhost:9096",
	})))
	require.ErrorContains(t, err, "FUNCTION_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_ParsesShutdownTimeout(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_SHUTDOWN_TIMEOUT": "45s"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)
	for _, raw := range []string{"soon", "-5s", "0s"} {
		_, err = loadConfig(envFrom(requiredEnv(map[string]string{"FUNCTION_ADMIN_SHUTDOWN_TIMEOUT": raw})))
		require.ErrorContains(t, err, "FUNCTION_ADMIN_SHUTDOWN_TIMEOUT", raw)
	}
}
