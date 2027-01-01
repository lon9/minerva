package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// bareEnv looks variables up in m only.
func bareEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// envFrom is m on top of every variable build-admin cannot start without.
func envFrom(m map[string]string) func(string) string {
	env := map[string]string{
		"BUILD_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:9100",
		"BUILD_ADMIN_PROJECT_ADDR":            "http://localhost:8080",
		"BUILD_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"BUILD_ADMIN_HYDRA_CLIENT_ID":         "build",
		"BUILD_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
	}
	maps.Copy(env, m)
	return bareEnv(env)
}

func TestLoadConfig_RequiresTheProjectIAMAndHydraVariables(t *testing.T) {
	_, err := loadConfig(bareEnv(map[string]string{}))

	require.Error(t, err)
	for _, name := range []string{
		"BUILD_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "BUILD_ADMIN_PROJECT_ADDR",
		"BUILD_ADMIN_HYDRA_TOKEN_URL", "BUILD_ADMIN_HYDRA_CLIENT_ID", "BUILD_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8097", cfg.HTTPAddr)
	require.Equal(t, ":8098", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "build", cfg.AuditSourceService)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Empty(t, cfg.AuditWriterAddr, "audit recording is off unless configured")
}

func TestLoadConfig_AcceptsAuditWithHydraVariables(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{
		"BUILD_ADMIN_AUDIT_WRITER_ADDR":          "localhost:9096",
		"BUILD_ADMIN_HYDRA_TOKEN_URL":            "http://localhost:4444/oauth2/token",
		"BUILD_ADMIN_HYDRA_CLIENT_ID":            "build",
		"BUILD_ADMIN_HYDRA_CLIENT_SECRET":        "secret",
		"BUILD_ADMIN_HTTP_ADDR":                  ":9000",
		"BUILD_ADMIN_SERVICE_OPERATOR_HTTP_ADDR": ":9001",
	}))

	require.NoError(t, err)
	require.Equal(t, "localhost:9096", cfg.AuditWriterAddr)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	bad := map[string]string{"BUILD_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"}
	_, err := loadConfig(envFrom(bad))
	require.NoError(t, err, "an unused audit setting must not block startup")

	bad["BUILD_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"
	bad["BUILD_ADMIN_HYDRA_TOKEN_URL"] = "http://h"
	bad["BUILD_ADMIN_HYDRA_CLIENT_ID"] = "id"
	bad["BUILD_ADMIN_HYDRA_CLIENT_SECRET"] = "s"
	_, err = loadConfig(envFrom(bad))
	require.ErrorContains(t, err, "BUILD_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_ParsesShutdownTimeout(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_SHUTDOWN_TIMEOUT": "45s"}))
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)

	for _, raw := range []string{"soon", "-5s", "0s"} {
		_, err = loadConfig(envFrom(map[string]string{"BUILD_ADMIN_SHUTDOWN_TIMEOUT": raw}))
		require.ErrorContains(t, err, "BUILD_ADMIN_SHUTDOWN_TIMEOUT", raw)
	}
}

func TestLoadConfig_ParsesMaxBuildTimeout(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_TIMEOUT_MAX": "45m"}))

	require.NoError(t, err)
	require.Equal(t, 45*time.Minute, cfg.MaxBuildTimeout)
}

func TestLoadConfig_RejectsBadMaxBuildTimeout(t *testing.T) {
	for _, raw := range []string{"soon", "0s", "-5m"} {
		_, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_TIMEOUT_MAX": raw}))

		require.ErrorContains(t, err, "BUILD_ADMIN_TIMEOUT_MAX", raw)
	}
}

func TestLoadConfig_ParsesMaxQueuedBuildsPerEnvironment(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_MAX_QUEUED_PER_ENV": "5"}))

	require.NoError(t, err)
	require.Equal(t, 5, cfg.MaxQueuedPerEnvironment)
}

func TestLoadConfig_RejectsBadMaxQueuedBuildsPerEnvironment(t *testing.T) {
	for _, raw := range []string{"many", "0", "-3"} {
		_, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_MAX_QUEUED_PER_ENV": raw}))

		require.ErrorContains(t, err, "BUILD_ADMIN_MAX_QUEUED_PER_ENV", raw)
	}
}

func TestLoadConfig_AllowedImageRegistriesAreOwnRegistryPlusPlatformList(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{
		"BUILD_ADMIN_REGISTRY_HOST":         "Registry.Example.com",
		"PLATFORM_ALLOWED_IMAGE_REGISTRIES": " ghcr.io , docker.io,,registry.example.com ",
	}))

	require.NoError(t, err)
	require.Equal(t, []string{"registry.example.com", "ghcr.io", "docker.io"}, cfg.AllowedImageRegistries)
}

func TestLoadConfig_AllowedImageRegistriesDefaultToOwnRegistryOnly(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_REGISTRY_HOST": "registry.example.com"}))

	require.NoError(t, err)
	require.Equal(t, []string{"registry.example.com"}, cfg.AllowedImageRegistries)
}

func TestLoadConfig_AllowedImageRegistriesEmptyWhenNothingConfigured(t *testing.T) {
	cfg, err := loadConfig(envFrom(nil))

	require.NoError(t, err)
	require.Empty(t, cfg.AllowedImageRegistries)
}

func TestLoadConfig_RejectsMalformedAllowedImageRegistry(t *testing.T) {
	for _, raw := range []string{"https://ghcr.io", "ghcr.io/org", "ghcr io", "user@ghcr.io", "*.example.com"} {
		_, err := loadConfig(envFrom(map[string]string{"PLATFORM_ALLOWED_IMAGE_REGISTRIES": raw}))

		require.ErrorContains(t, err, "PLATFORM_ALLOWED_IMAGE_REGISTRIES", raw)
	}
}

func TestLoadConfig_RejectsMalformedOwnRegistryHost(t *testing.T) {
	_, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_REGISTRY_HOST": "https://registry.example.com"}))

	require.ErrorContains(t, err, "BUILD_ADMIN_REGISTRY_HOST")
}

func TestLoadConfig_AcceptsIAMPlatformAdminWithHydraVariables(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{
		"BUILD_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:9090",
		"BUILD_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"BUILD_ADMIN_HYDRA_CLIENT_ID":         "build",
		"BUILD_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
	}))

	require.NoError(t, err)
	require.Equal(t, "localhost:9090", cfg.IAMPlatformAdminAddr)
}

func TestLoadConfig_LogRetrievalIsOffUnlessConfigured(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Empty(t, cfg.StoragePlatformAdminAddr)
	require.Empty(t, cfg.LogsS3Endpoint)
}

func TestLoadConfig_AcceptsLogRetrievalWithHydraVariables(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{
		"BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR": "localhost:8102",
		"BUILD_ADMIN_LOGS_S3_ENDPOINT":            "http://localhost:8333",
		"BUILD_ADMIN_HYDRA_TOKEN_URL":             "http://localhost:4444/oauth2/token",
		"BUILD_ADMIN_HYDRA_CLIENT_ID":             "build",
		"BUILD_ADMIN_HYDRA_CLIENT_SECRET":         "secret",
	}))

	require.NoError(t, err)
	require.Equal(t, "localhost:8102", cfg.StoragePlatformAdminAddr)
	require.Equal(t, "http://localhost:8333", cfg.LogsS3Endpoint)
}

func TestLoadConfig_LogRetrievalRequiresBothStorageSettings(t *testing.T) {
	hydra := map[string]string{
		"BUILD_ADMIN_HYDRA_TOKEN_URL":     "http://localhost:4444/oauth2/token",
		"BUILD_ADMIN_HYDRA_CLIENT_ID":     "build",
		"BUILD_ADMIN_HYDRA_CLIENT_SECRET": "secret",
	}
	for name, setting := range map[string]map[string]string{
		"addr only":     {"BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR": "localhost:8102"},
		"endpoint only": {"BUILD_ADMIN_LOGS_S3_ENDPOINT": "http://localhost:8333"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{}
			maps.Copy(env, hydra)
			maps.Copy(env, setting)

			_, err := loadConfig(envFrom(env))

			require.ErrorContains(t, err, "BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR")
			require.ErrorContains(t, err, "BUILD_ADMIN_LOGS_S3_ENDPOINT")
		})
	}
}

func TestLoadConfig_RejectsNonHTTPLogsS3Endpoint(t *testing.T) {
	_, err := loadConfig(envFrom(map[string]string{
		"BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR": "localhost:8102",
		"BUILD_ADMIN_LOGS_S3_ENDPOINT":            "localhost:8333",
		"BUILD_ADMIN_HYDRA_TOKEN_URL":             "http://localhost:4444/oauth2/token",
		"BUILD_ADMIN_HYDRA_CLIENT_ID":             "build",
		"BUILD_ADMIN_HYDRA_CLIENT_SECRET":         "secret",
	}))

	require.ErrorContains(t, err, "BUILD_ADMIN_LOGS_S3_ENDPOINT")
}

func TestLoadConfig_OwnRegistryHostIsNormalized(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"BUILD_ADMIN_REGISTRY_HOST": " Registry.Example.com "}))

	require.NoError(t, err)
	require.Equal(t, "registry.example.com", cfg.OwnRegistryHost)
}
