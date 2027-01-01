package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadGitHubTokensConfig_unsetMeansDisabled(t *testing.T) {
	cfg, err := loadGitHubTokensConfig(envFrom(nil))

	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestLoadGitHubTokensConfig_readsAllSettings(t *testing.T) {
	cfg, err := loadGitHubTokensConfig(envFrom(map[string]string{
		"BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR": "localhost:8001",
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL":           "https://hydra.example.test/oauth2/token",
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID":           "build-service",
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET":       "s3cret",
	}))

	require.NoError(t, err)
	require.Equal(t, "localhost:8001", cfg.ApplicationPlatformAddr)
	require.Equal(t, "build-service", cfg.HydraClientID)
}

func TestLoadGitHubTokensConfig_aPartialSettingIsAnError(t *testing.T) {
	_, err := loadGitHubTokensConfig(envFrom(map[string]string{"BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR": "localhost:8001"}))

	require.ErrorContains(t, err, "BUILD_CONTROLLER_HYDRA_CLIENT_ID")
}

func TestLoadGitHubTokensConfig_rejectsANonHTTPTokenURL(t *testing.T) {
	_, err := loadGitHubTokensConfig(envFrom(map[string]string{
		"BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR": "localhost:8001",
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL":           "hydra",
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID":           "id",
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET":       "s",
	}))

	require.ErrorContains(t, err, "BUILD_CONTROLLER_HYDRA_TOKEN_URL")
}
