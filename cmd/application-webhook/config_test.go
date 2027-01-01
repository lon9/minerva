package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig_DefaultsNeedNoEnvironment(t *testing.T) {
	// Act
	cfg, err := loadConfig(env(nil))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8108", cfg.HTTPAddr)
	require.Equal(t, "paas-system", cfg.SecretNamespace)
	require.Equal(t, int64(1<<20), cfg.MaxBodyBytes)
	require.Equal(t, "application", cfg.AuditSourceService)
	require.Empty(t, cfg.AuditWriterAddr)
}

func TestLoadConfig_RejectsInvalidValues(t *testing.T) {
	tests := map[string]map[string]string{
		"non-positive body limit":   {"APPLICATION_WEBHOOK_MAX_BODY_BYTES": "0"},
		"non-numeric body limit":    {"APPLICATION_WEBHOOK_MAX_BODY_BYTES": "big"},
		"bad shutdown timeout":      {"APPLICATION_WEBHOOK_SHUTDOWN_TIMEOUT": "-1s"},
		"bad queue limit":           {"APPLICATION_WEBHOOK_MAX_QUEUED_PER_ENV": "x"},
		"audit without credentials": {"APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR": "audit:9096"},
		"bad audit source service":  {"APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR": "a:1", "APPLICATION_WEBHOOK_HYDRA_TOKEN_URL": "u", "APPLICATION_WEBHOOK_HYDRA_CLIENT_ID": "i", "APPLICATION_WEBHOOK_HYDRA_CLIENT_SECRET": "s", "APPLICATION_WEBHOOK_AUDIT_SOURCE_SERVICE": "Bad_Name"},
	}
	for name, vars := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := loadConfig(env(vars))

			// Assert
			require.Error(t, err)
		})
	}
}

func TestLoadConfig_ReadsOverrides(t *testing.T) {
	// Arrange
	vars := map[string]string{
		"APPLICATION_WEBHOOK_HTTP_ADDR":          ":9999",
		"APPLICATION_WEBHOOK_SECRET_NAMESPACE":   "sys",
		"APPLICATION_WEBHOOK_MAX_BODY_BYTES":     "2048",
		"APPLICATION_WEBHOOK_SHUTDOWN_TIMEOUT":   "5s",
		"APPLICATION_WEBHOOK_MAX_QUEUED_PER_ENV": "7",
	}

	// Act
	cfg, err := loadConfig(env(vars))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":9999", cfg.HTTPAddr)
	require.Equal(t, "sys", cfg.SecretNamespace)
	require.Equal(t, int64(2048), cfg.MaxBodyBytes)
	require.Equal(t, 5*time.Second, cfg.ShutdownTimeout)
	require.Equal(t, 7, cfg.MaxQueuedPerEnvironment)
}

func TestLoadConfig_GitHubAppWebhookIsOffByDefaultAndNeedsBothSettings(t *testing.T) {
	cfg, err := loadConfig(env(nil))
	require.NoError(t, err)
	require.Nil(t, cfg.GitHubApp)

	cfg, err = loadConfig(env(map[string]string{
		"APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF": "env:GITHUB_APP_WEBHOOK_SECRET",
		"APPLICATION_WEBHOOK_GITHUB_APP_NAMESPACE":          "paas-system",
	}))
	require.NoError(t, err)
	require.Equal(t, "env:GITHUB_APP_WEBHOOK_SECRET", cfg.GitHubApp.WebhookSecretRef)
	require.Equal(t, "paas-system", cfg.GitHubApp.InstallationsNamespace)
}

func TestLoadConfig_GitHubAppWebhookRejectsPartialOrInvalidSettings(t *testing.T) {
	tests := map[string]map[string]string{
		"secret without namespace": {"APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF": "env:X"},
		"namespace without secret": {"APPLICATION_WEBHOOK_GITHUB_APP_NAMESPACE": "paas-system"},
		"bad namespace":            {"APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF": "env:X", "APPLICATION_WEBHOOK_GITHUB_APP_NAMESPACE": "Not A Namespace"},
	}
	for name, vars := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := loadConfig(env(vars))

			require.Error(t, err)
		})
	}
}
