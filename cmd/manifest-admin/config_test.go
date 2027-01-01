package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	t.Run("needs the gateway", func(t *testing.T) {
		_, err := loadConfig(func(string) string { return "" })
		require.ErrorContains(t, err, "MANIFEST_ADMIN_GATEWAY_URL")
	})

	t.Run("has its own default ports", func(t *testing.T) {
		cfg, err := loadConfig(func(k string) string {
			return map[string]string{"MANIFEST_ADMIN_GATEWAY_URL": "localhost:8000", "MANIFEST_ADMIN_DATABASE_URL": "postgres://db"}[k]
		})
		require.NoError(t, err)
		assert.Equal(t, ":8134", cfg.HTTPAddr)
		assert.Equal(t, ":8135", cfg.ServiceOperatorHTTPAddr)
		assert.Equal(t, "localhost:8000", cfg.GatewayURL)
	})

	t.Run("refuses a limit that is not a positive number", func(t *testing.T) {
		_, err := loadConfig(func(k string) string {
			return map[string]string{"MANIFEST_ADMIN_GATEWAY_URL": "g:1", "MANIFEST_ADMIN_DATABASE_URL": "postgres://db", "MANIFEST_ADMIN_MAX_CONCURRENT": "0"}[k]
		})
		require.ErrorContains(t, err, "MANIFEST_ADMIN_MAX_CONCURRENT")
	})

	t.Run("needs the database, and a credential once audit is on", func(t *testing.T) {
		env := map[string]string{"MANIFEST_ADMIN_GATEWAY_URL": "g:1"}
		_, err := loadConfig(func(k string) string { return env[k] })
		require.ErrorContains(t, err, "MANIFEST_ADMIN_DATABASE_URL")
		env["MANIFEST_ADMIN_DATABASE_URL"] = "postgres://db"
		env["MANIFEST_ADMIN_AUDIT_WRITER_ADDR"] = "audit:9"
		_, err = loadConfig(func(k string) string { return env[k] })
		require.ErrorContains(t, err, "MANIFEST_ADMIN_HYDRA_CLIENT_SECRET")
	})

	t.Run("publishing needs both platform addresses and a credential", func(t *testing.T) {
		env := map[string]string{
			"MANIFEST_ADMIN_GATEWAY_URL": "g:1", "MANIFEST_ADMIN_DATABASE_URL": "postgres://db",
			"MANIFEST_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR": "org:1",
		}
		load := func() (config, error) { return loadConfig(func(k string) string { return env[k] }) }
		_, err := load()
		require.ErrorContains(t, err, "MANIFEST_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR")
		env["MANIFEST_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"] = "project:1"
		_, err = load()
		require.ErrorContains(t, err, "MANIFEST_ADMIN_HYDRA_CLIENT_ID")
		env["MANIFEST_ADMIN_HYDRA_TOKEN_URL"] = "http://hydra/token"
		env["MANIFEST_ADMIN_HYDRA_CLIENT_ID"] = "id"
		env["MANIFEST_ADMIN_HYDRA_CLIENT_SECRET"] = "secret"
		cfg, err := load()
		require.NoError(t, err)
		assert.Equal(t, "org:1", cfg.OrganizationPlatformAdminAddr)
		assert.Equal(t, "project:1", cfg.ProjectPlatformAdminAddr)
	})
}
