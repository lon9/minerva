package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/kv"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func required() map[string]string {
	return map[string]string{
		"KV_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:8001", "KV_ADMIN_PROJECT_ADDR": "localhost:8000",
		"KV_ADMIN_HYDRA_TOKEN_URL": "http://hydra/token", "KV_ADMIN_HYDRA_CLIENT_ID": "id", "KV_ADMIN_HYDRA_CLIENT_SECRET": "secret",
	}
}

func TestLoadConfig_DefaultsWhenOnlyTheRequiredVarsAreSet(t *testing.T) {
	// Act
	cfg, err := loadConfig(env(required()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8128", cfg.HTTPAddr)
	require.Equal(t, ":8129", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "kv", cfg.AuditSourceService)
	require.Equal(t, kv.DefaultLimits, cfg.Limits)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
}

func TestLoadConfig_MissingRequiredVarsAreNamed(t *testing.T) {
	// Act
	_, err := loadConfig(env(map[string]string{}))

	// Assert
	require.ErrorContains(t, err, "KV_ADMIN_PROJECT_ADDR")
	require.ErrorContains(t, err, "KV_ADMIN_HYDRA_CLIENT_SECRET")
}

func TestLoadConfig_OverridesLimitsAndRejectsBadValues(t *testing.T) {
	t.Run("override", func(t *testing.T) {
		// Arrange
		m := required()
		m["KV_ADMIN_MAX_KVSTORES"], m["KV_ADMIN_MAX_TOTAL_MAXMEMORY_MIB"] = "3", "512"

		// Act
		cfg, err := loadConfig(env(m))

		// Assert
		require.NoError(t, err)
		require.Equal(t, kv.Limits{MaxKVStores: 3, MaxTotalMaxmemoryMiB: 512}, cfg.Limits)
	})
	for _, bad := range []string{"0", "-1", "many"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			// Arrange
			m := required()
			m["KV_ADMIN_MAX_KVSTORES"] = bad

			// Act
			_, err := loadConfig(env(m))

			// Assert
			require.ErrorContains(t, err, "KV_ADMIN_MAX_KVSTORES")
		})
	}
}

func TestLoadConfig_RejectsABadAuditSourceOnlyWhenAuditIsOn(t *testing.T) {
	// Arrange
	off := required()
	off["KV_ADMIN_AUDIT_SOURCE_SERVICE"] = "Bad Name"
	on := required()
	on["KV_ADMIN_AUDIT_SOURCE_SERVICE"] = "Bad Name"
	on["KV_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"

	// Act
	_, errOff := loadConfig(env(off))
	_, errOn := loadConfig(env(on))

	// Assert
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "KV_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_RejectsABadShutdownTimeout(t *testing.T) {
	// Arrange
	m := required()
	m["KV_ADMIN_SHUTDOWN_TIMEOUT"] = "soon"

	// Act
	_, err := loadConfig(env(m))

	// Assert
	require.ErrorContains(t, err, "KV_ADMIN_SHUTDOWN_TIMEOUT")
}
