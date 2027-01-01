package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func requiredEnv() map[string]string {
	return map[string]string{
		"APPLICATION_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:8093",
		"APPLICATION_ADMIN_PROJECT_ADDR":            "localhost:8000",
		"APPLICATION_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"APPLICATION_ADMIN_HYDRA_CLIENT_ID":         "application",
		"APPLICATION_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
		"PLATFORM_APPS_BASE_DOMAIN":                 "apps.example.com",
	}
}

func TestLoadConfig_RejectsAppsBaseDomainThatIsNotABareDNSName(t *testing.T) {
	for _, bad := range []string{"https://apps.example.com", "*.apps.example.com", "Apps.Example.com", "apps.example.com/"} {
		t.Run(bad, func(t *testing.T) {
			// Arrange
			env := requiredEnv()
			env["PLATFORM_APPS_BASE_DOMAIN"] = bad

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			require.ErrorContains(t, err, "PLATFORM_APPS_BASE_DOMAIN")
		})
	}
}

func TestLoadConfig_ReadsAppsBaseDomain(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv()))

	require.NoError(t, err)
	require.Equal(t, "apps.example.com", cfg.AppsBaseDomain)
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Arrange
	env := requiredEnv()

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8095", cfg.HTTPAddr)
	require.Equal(t, ":8096", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "application", cfg.AuditSourceService)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Empty(t, cfg.AuditWriterAddr, "audit recording is off unless configured")
}

func TestLoadConfig_ReportsEveryMissingRequiredVariable(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.Error(t, err)
	for name := range requiredEnv() {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_HonoursOverrides(t *testing.T) {
	// Arrange
	env := requiredEnv()
	env["APPLICATION_ADMIN_HTTP_ADDR"] = ":9999"
	env["APPLICATION_ADMIN_SHUTDOWN_TIMEOUT"] = "5s"
	env["APPLICATION_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":9999", cfg.HTTPAddr)
	require.Equal(t, 5*time.Second, cfg.ShutdownTimeout)
	require.Equal(t, "localhost:9096", cfg.AuditWriterAddr)
}

func TestLoadConfig_RejectsInvalidShutdownTimeout(t *testing.T) {
	for _, bad := range []string{"soon", "0s", "-3s"} {
		t.Run(bad, func(t *testing.T) {
			env := requiredEnv()
			env["APPLICATION_ADMIN_SHUTDOWN_TIMEOUT"] = bad

			_, err := loadConfig(envFrom(env))

			require.ErrorContains(t, err, "APPLICATION_ADMIN_SHUTDOWN_TIMEOUT")
		})
	}
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Arrange
	off := requiredEnv()
	off["APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE"] = "Not Valid"
	on := requiredEnv()
	on["APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE"] = "Not Valid"
	on["APPLICATION_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"

	// Act
	_, errOff := loadConfig(envFrom(off))
	_, errOn := loadConfig(envFrom(on))

	// Assert: a stray value must not stop a deployment that does not use audit.
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_OrphanReportIsOffUnlessProjectPlatformAddrIsSet(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv()))

	require.NoError(t, err)
	require.Empty(t, cfg.ProjectPlatformAdminAddr)
	require.Equal(t, time.Hour, cfg.OrphanReportInterval)
}

func TestLoadConfig_ReadsOrphanReportSettings(t *testing.T) {
	// Arrange
	env := requiredEnv()
	env["APPLICATION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"] = "localhost:8001"
	env["APPLICATION_ADMIN_ORPHAN_REPORT_INTERVAL"] = "30m"

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "localhost:8001", cfg.ProjectPlatformAdminAddr)
	require.Equal(t, 30*time.Minute, cfg.OrphanReportInterval)
}

func TestLoadConfig_RejectsNonPositiveOrphanReportInterval(t *testing.T) {
	for _, bad := range []string{"0s", "-1m", "soon"} {
		t.Run(bad, func(t *testing.T) {
			env := requiredEnv()
			env["APPLICATION_ADMIN_ORPHAN_REPORT_INTERVAL"] = bad

			_, err := loadConfig(envFrom(env))

			require.ErrorContains(t, err, "APPLICATION_ADMIN_ORPHAN_REPORT_INTERVAL")
		})
	}
}

func TestLoadConfig_WebhookSecretsAreOffUnlessANamespaceIsSet(t *testing.T) {
	// Arrange
	on := requiredEnv()
	on["APPLICATION_ADMIN_WEBHOOK_SECRET_NAMESPACE"] = "paas-system"

	// Act
	cfgOff, errOff := loadConfig(envFrom(requiredEnv()))
	cfgOn, errOn := loadConfig(envFrom(on))

	// Assert
	require.NoError(t, errOff)
	require.Empty(t, cfgOff.WebhookSecretNamespace)
	require.NoError(t, errOn)
	require.Equal(t, "paas-system", cfgOn.WebhookSecretNamespace)
}

func TestLoadConfig_EnablesRWXOnlyWhenTheStorageClassIsSet(t *testing.T) {
	// Arrange
	off := requiredEnv()
	on := requiredEnv()
	on["PLATFORM_VOLUME_RWX_STORAGE_CLASS"] = "longhorn-rwx"

	// Act
	offCfg, offErr := loadConfig(envFrom(off))
	onCfg, onErr := loadConfig(envFrom(on))

	// Assert
	require.NoError(t, offErr)
	require.NoError(t, onErr)
	require.False(t, offCfg.VolumeRWXEnabled)
	require.True(t, onCfg.VolumeRWXEnabled)
}
