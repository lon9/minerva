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
		"CONFIG_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:8093",
		"CONFIG_ADMIN_PROJECT_ADDR":            "localhost:8000",
		"CONFIG_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"CONFIG_ADMIN_HYDRA_CLIENT_ID":         "config",
		"CONFIG_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
		"CONFIG_ADMIN_ETCD_ENCRYPTION":         "confirmed",
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8106", cfg.HTTPAddr)
	require.Equal(t, ":8107", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "config", cfg.AuditSourceService)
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
	env["CONFIG_ADMIN_HTTP_ADDR"] = ":9999"
	env["CONFIG_ADMIN_SHUTDOWN_TIMEOUT"] = "5s"
	env["CONFIG_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"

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
			env["CONFIG_ADMIN_SHUTDOWN_TIMEOUT"] = bad

			_, err := loadConfig(envFrom(env))

			require.ErrorContains(t, err, "CONFIG_ADMIN_SHUTDOWN_TIMEOUT")
		})
	}
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Arrange
	off := requiredEnv()
	off["CONFIG_ADMIN_AUDIT_SOURCE_SERVICE"] = "Not Valid"
	on := requiredEnv()
	on["CONFIG_ADMIN_AUDIT_SOURCE_SERVICE"] = "Not Valid"
	on["CONFIG_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"

	// Act
	_, errOff := loadConfig(envFrom(off))
	_, errOn := loadConfig(envFrom(on))

	// Assert: a stray value must not stop a deployment that does not use audit.
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "CONFIG_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_GarbageCollectionDefaultsAndOverrides(t *testing.T) {
	// Arrange
	env := requiredEnv()

	// Act
	defaults, err := loadConfig(envFrom(env))
	env["CONFIG_ADMIN_GC_INTERVAL"] = "15m"
	env["CONFIG_ADMIN_REVISION_RETENTION_COUNT"] = "25"
	overridden, overrideErr := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.Equal(t, time.Hour, defaults.GCInterval)
	require.Equal(t, 10, defaults.RevisionRetentionCount)
	require.NoError(t, overrideErr)
	require.Equal(t, 15*time.Minute, overridden.GCInterval)
	require.Equal(t, 25, overridden.RevisionRetentionCount)
}

func TestLoadConfig_RejectsInvalidGarbageCollectionSettings(t *testing.T) {
	for name, kv := range map[string][2]string{
		"zero interval":      {"CONFIG_ADMIN_GC_INTERVAL", "0s"},
		"malformed interval": {"CONFIG_ADMIN_GC_INTERVAL", "often"},
		"zero retention":     {"CONFIG_ADMIN_REVISION_RETENTION_COUNT", "0"},
		"negative retention": {"CONFIG_ADMIN_REVISION_RETENTION_COUNT", "-1"},
		"text retention":     {"CONFIG_ADMIN_REVISION_RETENTION_COUNT", "ten"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := requiredEnv()
			env[kv[0]] = kv[1]

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			require.ErrorContains(t, err, kv[0])
		})
	}
}

func TestLoadConfig_RequiresTheEtcdEncryptionDeclaration(t *testing.T) {
	// Arrange
	env := requiredEnv()
	delete(env, "CONFIG_ADMIN_ETCD_ENCRYPTION")

	// Act
	_, err := loadConfig(envFrom(env))

	// Assert
	require.ErrorContains(t, err, "CONFIG_ADMIN_ETCD_ENCRYPTION")
}

func TestLoadConfig_AcceptsOnlyKnownEtcdEncryptionDeclarations(t *testing.T) {
	// Arrange
	env := requiredEnv()

	// Act
	confirmed, confirmedErr := loadConfig(envFrom(env))
	env["CONFIG_ADMIN_ETCD_ENCRYPTION"] = "disabled-for-dev"
	dev, devErr := loadConfig(envFrom(env))
	env["CONFIG_ADMIN_ETCD_ENCRYPTION"] = "yes"
	_, badErr := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, confirmedErr)
	require.False(t, confirmed.EtcdEncryptionDisabledForDev)
	require.NoError(t, devErr)
	require.True(t, dev.EtcdEncryptionDisabledForDev)
	require.ErrorContains(t, badErr, "CONFIG_ADMIN_ETCD_ENCRYPTION")
}

func TestLoadConfig_SecretPlatformAddrIsOptional(t *testing.T) {
	for _, value := range []string{"", "localhost:8001"} {
		env := requiredEnv()
		env["CONFIG_ADMIN_SECRET_PLATFORM_ADDR"] = value

		cfg, err := loadConfig(envFrom(env))

		require.NoError(t, err)
		require.Equal(t, value, cfg.SecretPlatformAddr)
	}
}
