package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/workspace"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func required() map[string]string {
	return map[string]string{
		"WORKSPACE_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:8001", "WORKSPACE_ADMIN_PROJECT_ADDR": "localhost:8000",
		"WORKSPACE_ADMIN_HYDRA_TOKEN_URL": "http://hydra/token", "WORKSPACE_ADMIN_HYDRA_CLIENT_ID": "id", "WORKSPACE_ADMIN_HYDRA_CLIENT_SECRET": "secret",
	}
}

func TestLoadConfig_AllowsNoImageByDefault(t *testing.T) {
	cfg, err := loadConfig(env(required()))

	require.NoError(t, err)
	require.Equal(t, ":8132", cfg.HTTPAddr)
	require.Equal(t, ":8133", cfg.ServiceOperatorHTTPAddr)
	require.Empty(t, cfg.Images.Platform)
	require.Empty(t, cfg.Images.RegistryHost)
	require.Equal(t, workspace.DefaultMaxWorkspaces, cfg.MaxWorkspaces)
}

func TestLoadConfig_ReadsTheImageListAndRegistry(t *testing.T) {
	m := required()
	m["WORKSPACE_ADMIN_IMAGES"] = "debian:stable, python:3@sha256:abc\nnode:24"
	m["WORKSPACE_ADMIN_REGISTRY_HOST"] = "Registry.Example.com"
	m["WORKSPACE_ADMIN_MAX_WORKSPACES"] = "3"

	cfg, err := loadConfig(env(m))

	require.NoError(t, err)
	require.Equal(t, []string{"debian:stable", "python:3@sha256:abc", "node:24"}, cfg.Images.Platform)
	require.Equal(t, "registry.example.com", cfg.Images.RegistryHost)
	require.Equal(t, 3, cfg.MaxWorkspaces)
}

func TestLoadConfig_Rejects(t *testing.T) {
	for name, value := range map[string]string{
		"WORKSPACE_ADMIN_MAX_WORKSPACES": "0",
		"WORKSPACE_ADMIN_REGISTRY_HOST":  "https://registry.example.com",
		"WORKSPACE_ADMIN_PROJECT_ADDR":   "",
	} {
		m := required()
		m[name] = value

		_, err := loadConfig(env(m))

		require.ErrorContains(t, err, name)
	}
}
