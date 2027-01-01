package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadBuildControllerConfig_readsTheClusterArch(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_ARCH"] = "arm64"
	delete(env, "BUILD_CONTROLLER_BUILDPACKS_IMAGE")
	delete(env, "BUILD_CONTROLLER_BUILDPACKS_RUN_IMAGE")

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, "arm64", cfg.Arch)
}

func TestLoadBuildControllerConfig_defaultsToAmd64(t *testing.T) {
	cfg, err := loadBuildControllerConfig(envFrom(completeEnv()))

	require.NoError(t, err)
	require.Equal(t, "amd64", cfg.Arch)
}

func TestLoadBuildControllerConfig_rejectsAnUnknownArch(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_ARCH"] = "linux/arm64"

	_, err := loadBuildControllerConfig(envFrom(env))

	require.ErrorContains(t, err, "linux/arm64")
}
