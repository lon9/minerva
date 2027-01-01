package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/secret"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func requiredEnv() map[string]string {
	return map[string]string{
		"SECRET_ADMIN_DATABASE_URL":              "postgres://x",
		"SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF": "k1=env:K",
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := loadConfig(envOf(requiredEnv()))

	require.NoError(t, err)
	require.Equal(t, ":8130", cfg.HTTPAddr)
	require.Equal(t, ":8131", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, secret.DefaultLimits, cfg.Limits)
	require.Equal(t, secret.DefaultAccessRate, cfg.AccessRate)
	require.Equal(t, secret.DefaultAccessBurst, cfg.AccessBurst)
	require.Equal(t, "secret", cfg.AuditSourceService)
}

func TestLoadConfigRequiresDatabaseAndKey(t *testing.T) {
	for name := range requiredEnv() {
		env := requiredEnv()
		delete(env, name)

		_, err := loadConfig(envOf(env))

		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfigRequiresHydraCredentialsToSendAudit(t *testing.T) {
	env := requiredEnv()
	env["SECRET_ADMIN_AUDIT_WRITER_ADDR"] = "audit:9096"

	_, err := loadConfig(envOf(env))

	require.ErrorContains(t, err, "SECRET_ADMIN_HYDRA_CLIENT_ID")
}

func TestLoadConfigOverrides(t *testing.T) {
	env := requiredEnv()
	env["SECRET_ADMIN_DELETE_GRACE"] = "1h"
	env["SECRET_ADMIN_MAX_SECRETS_PER_PROJECT"] = "5"
	env["SECRET_ADMIN_MAX_VERSIONS_PER_SECRET"] = "6"
	env["SECRET_ADMIN_MAX_VALUE_BYTES"] = "7"
	env["SECRET_ADMIN_ACCESS_RATE_PER_SECOND"] = "2.5"
	env["SECRET_ADMIN_ACCESS_BURST"] = "8"
	env["SECRET_ADMIN_PURGE_INTERVAL"] = "9m"

	cfg, err := loadConfig(envOf(env))

	require.NoError(t, err)
	require.Equal(t, secret.Limits{MaxSecretsPerProject: 5, MaxVersionsPerSecret: 6, MaxValueBytes: 7, DeleteGrace: time.Hour}, cfg.Limits)
	require.Equal(t, 2.5, cfg.AccessRate)
	require.Equal(t, 8, cfg.AccessBurst)
	require.Equal(t, 9*time.Minute, cfg.PurgeInterval)
}

func TestLoadConfigRejectsNonPositiveValues(t *testing.T) {
	for _, name := range []string{
		"SECRET_ADMIN_DELETE_GRACE", "SECRET_ADMIN_MAX_SECRETS_PER_PROJECT", "SECRET_ADMIN_MAX_VERSIONS_PER_SECRET",
		"SECRET_ADMIN_MAX_VALUE_BYTES", "SECRET_ADMIN_ACCESS_RATE_PER_SECOND", "SECRET_ADMIN_ACCESS_BURST",
		"SECRET_ADMIN_PURGE_INTERVAL", "SECRET_ADMIN_DATABASE_MAX_CONNS", "SECRET_ADMIN_SHUTDOWN_TIMEOUT",
	} {
		for _, bad := range []string{"0", "-1", "x", "NaN"} {
			env := requiredEnv()
			env[name] = bad

			_, err := loadConfig(envOf(env))

			require.ErrorContains(t, err, name, "value %q", bad)
		}
	}
}
