package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadConfig_TheAIFeaturesNeedValkey(t *testing.T) {
	env := map[string]string{
		"AI_ADMIN_DATABASE_URL": "x", "AI_ADMIN_SECRET_ENCRYPTION_KEY_REF": "x", "AI_ADMIN_HYDRA_TOKEN_URL": "x",
		"AI_ADMIN_HYDRA_CLIENT_ID": "x", "AI_ADMIN_HYDRA_CLIENT_SECRET": "x",
		"AI_ADMIN_ORGANIZATION_PLATFORM_ADDR": "x", "AI_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "x",
	}
	get := func(k string) string { return env[k] }

	_, err := loadConfig(get)
	require.NoError(t, err, "without a gateway there are no AI runs to keep")

	env["AI_ADMIN_GATEWAY_URL"] = "localhost:8000"
	_, err = loadConfig(get)
	require.ErrorContains(t, err, "AI_ADMIN_VALKEY_ADDR")

	env["AI_ADMIN_VALKEY_ADDR"], env["AI_ADMIN_VALKEY_USERNAME"], env["AI_ADMIN_VALKEY_PASSWORD"] = "localhost:6379", "ai", "p"
	cfg, err := loadConfig(get)
	require.NoError(t, err)
	require.Equal(t, "ai", cfg.ValkeyUsername)
	require.Equal(t, "p", cfg.ValkeyPassword)
}
