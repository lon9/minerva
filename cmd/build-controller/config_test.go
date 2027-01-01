package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/build"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func completeEnv() map[string]string {
	return map[string]string{
		"BUILD_CONTROLLER_REGISTRY_HOST":    "registry.example.test",
		"BUILD_CONTROLLER_BUILDKIT_IMAGE":   "moby/buildkit:v0.35.2-rootless",
		"BUILD_CONTROLLER_BUILDPACKS_IMAGE": "paketobuildpacks/builder-jammy-base:latest",
		"BUILD_CONTROLLER_GIT_IMAGE":        "alpine/git:v2.56.1",
		"BUILD_CONTROLLER_PUSH_IMAGE":       "gcr.io/go-containerregistry/crane:debug",

		"BUILD_CONTROLLER_BUILDPACKS_RUN_IMAGE": "index.docker.io/paketobuildpacks/run-jammy-base:latest",
	}
}

func registryTokenEnv() map[string]string {
	return map[string]string{
		"BUILD_CONTROLLER_REGISTRY_TOKEN_URL":     "https://registry-admin.example.test/token",
		"BUILD_CONTROLLER_REGISTRY_TOKEN_SERVICE": "registry.example.test",
		"BUILD_CONTROLLER_REGISTRY_CLIENT_ID":     "build-controller",
		"BUILD_CONTROLLER_REGISTRY_CLIENT_SECRET": "s3cret",
	}
}

func TestLoadRegistryTokenClient_buildsClientFromCompleteEnvironment(t *testing.T) {
	client, err := loadRegistryTokenClient(envFrom(registryTokenEnv()))

	require.NoError(t, err)
	require.NotNil(t, client)
	require.Equal(t, "https://registry-admin.example.test/token", client.TokenURL)
	require.Equal(t, "registry.example.test", client.Service)
	require.Equal(t, "build-controller", client.ClientID)
	require.Equal(t, "s3cret", client.ClientSecret)
}

func TestLoadRegistryTokenClient_isDisabledWhenNothingIsConfigured(t *testing.T) {
	client, err := loadRegistryTokenClient(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Nil(t, client, "a nil issuer keeps the push container unauthenticated, as before")
}

func TestLoadRegistryTokenClient_partialConfigurationFailsNamingTheMissingVariable(t *testing.T) {
	for key := range registryTokenEnv() {
		t.Run(key, func(t *testing.T) {
			env := registryTokenEnv()
			delete(env, key)

			_, err := loadRegistryTokenClient(envFrom(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func TestLoadBuildControllerConfig_parsesCompleteEnvironment(t *testing.T) {
	cfg, err := loadBuildControllerConfig(envFrom(completeEnv()))

	require.NoError(t, err)
	require.Equal(t, "registry.example.test", cfg.RegistryHost)
	require.Equal(t, "moby/buildkit:v0.35.2-rootless", cfg.BuildKitImage)
	require.Equal(t, "paketobuildpacks/builder-jammy-base:latest", cfg.BuildpacksImage)
	require.Equal(t, "alpine/git:v2.56.1", cfg.GitImage)
	require.Equal(t, "gcr.io/go-containerregistry/crane:debug", cfg.PushImage)
	require.Equal(t, "index.docker.io/paketobuildpacks/run-jammy-base:latest", cfg.BuildpacksRunImage)
}

func TestLoadBuildControllerConfig_parsesRegistryPlainHTTP(t *testing.T) {
	// Arrange
	env := completeEnv()
	off, err := loadBuildControllerConfig(envFrom(env))
	require.NoError(t, err)
	env["BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP"] = "true"

	// Act
	on, err := loadBuildControllerConfig(envFrom(env))
	env["BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP"] = "maybe"
	_, bad := loadBuildControllerConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.False(t, off.RegistryPlainHTTP)
	require.True(t, on.RegistryPlainHTTP)
	require.ErrorContains(t, bad, "BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP")
}

func TestLoadBuildControllerConfig_failsFastNamingTheMissingVariable(t *testing.T) {
	for key := range completeEnv() {
		t.Run(key, func(t *testing.T) {
			env := completeEnv()
			delete(env, key)

			_, err := loadBuildControllerConfig(envFrom(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func TestLoadBuildControllerConfig_parsesOptionalBuildResources(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_POD_REQUESTS"] = "cpu=1,memory=2Gi"
	env["BUILD_CONTROLLER_POD_LIMITS"] = "cpu=4,memory=8Gi,ephemeral-storage=20Gi"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, "1", cfg.BuildRequests.Cpu().String())
	require.Equal(t, "8Gi", cfg.BuildLimits.Memory().String())
	require.Equal(t, "20Gi", cfg.BuildLimits.StorageEphemeral().String())
}

func TestLoadBuildControllerConfig_rejectsMalformedBuildResources(t *testing.T) {
	for name, value := range map[string]string{"no equals": "cpu", "bad quantity": "cpu=lots", "empty name": "=1"} {
		t.Run(name, func(t *testing.T) {
			env := completeEnv()
			env["BUILD_CONTROLLER_POD_LIMITS"] = value

			_, err := loadBuildControllerConfig(envFrom(env))

			require.ErrorContains(t, err, "BUILD_CONTROLLER_POD_LIMITS")
		})
	}
}

func TestLoadBuildControllerConfig_parsesOptionalTimeouts(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_TIMEOUT_DEFAULT"] = "10m"
	env["BUILD_CONTROLLER_TIMEOUT_MAX"] = "45m"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, 10*time.Minute, cfg.DefaultTimeout)
	require.Equal(t, 45*time.Minute, cfg.MaxTimeout)
}

func TestLoadBuildControllerConfig_rejectsBadTimeouts(t *testing.T) {
	tests := map[string]struct {
		extra   map[string]string
		wantErr string
	}{
		"unparseable":       {map[string]string{"BUILD_CONTROLLER_TIMEOUT_DEFAULT": "soon"}, "BUILD_CONTROLLER_TIMEOUT_DEFAULT"},
		"non-positive":      {map[string]string{"BUILD_CONTROLLER_TIMEOUT_MAX": "0s"}, "BUILD_CONTROLLER_TIMEOUT_MAX"},
		"default above max": {map[string]string{"BUILD_CONTROLLER_TIMEOUT_DEFAULT": "50m", "BUILD_CONTROLLER_TIMEOUT_MAX": "40m"}, "exceeds max timeout"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			env := completeEnv()
			maps.Copy(env, tt.extra)

			_, err := loadBuildControllerConfig(envFrom(env))

			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestLoadBuildControllerConfig_readsUnreferencedTTL(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_UNREFERENCED_TTL"] = "168h"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, 168*time.Hour, cfg.UnreferencedTTL)
}

func TestLoadBuildControllerConfig_leavesTTLDeletionOffWhenUnset(t *testing.T) {
	cfg, err := loadBuildControllerConfig(envFrom(completeEnv()))

	require.NoError(t, err)
	require.Zero(t, cfg.UnreferencedTTL)
}

func TestLoadBuildControllerConfig_defaultsTTLToSevenDaysWhenTagCleanupIsOn(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR"] = "localhost:8000"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, 7*24*time.Hour, cfg.UnreferencedTTL)
}

func TestLoadBuildControllerConfig_explicitTTLOverridesTheCleanupDefault(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR"] = "localhost:8000"
	env["BUILD_CONTROLLER_UNREFERENCED_TTL"] = "24h"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, 24*time.Hour, cfg.UnreferencedTTL)
}

func TestLoadBuildControllerConfig_rejectsBadUnreferencedTTL(t *testing.T) {
	for _, raw := range []string{"a week", "0s", "-1h"} {
		env := completeEnv()
		env["BUILD_CONTROLLER_UNREFERENCED_TTL"] = raw

		_, err := loadBuildControllerConfig(envFrom(env))

		require.ErrorContains(t, err, "BUILD_CONTROLLER_UNREFERENCED_TTL", raw)
	}
}

func TestLoadBuildControllerConfig_parsesConcurrencyLimits(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_CONCURRENCY_PER_ENV"] = "3"
	env["BUILD_CONTROLLER_CONCURRENCY_GLOBAL"] = "20"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, 3, cfg.ConcurrencyPerEnv)
	require.Equal(t, 20, cfg.ConcurrencyGlobal)
}

func TestLoadBuildControllerConfig_rejectsBadConcurrencyLimits(t *testing.T) {
	for _, key := range []string{"BUILD_CONTROLLER_CONCURRENCY_PER_ENV", "BUILD_CONTROLLER_CONCURRENCY_GLOBAL"} {
		for _, raw := range []string{"many", "0", "-1"} {
			env := completeEnv()
			env[key] = raw

			_, err := loadBuildControllerConfig(envFrom(env))

			require.ErrorContains(t, err, key, raw)
		}
	}
}

func logArchiveEnv() map[string]string {
	return map[string]string{
		"BUILD_CONTROLLER_STORAGE_PLATFORM_ADMIN_ADDR": "storage-admin.internal:9090",
		"BUILD_CONTROLLER_LOGS_S3_ENDPOINT":            "http://seaweedfs.example.test:8333",
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL":             "https://hydra.example.test/oauth2/token",
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID":             "build-service",
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET":         "s3cret",
	}
}

func TestLoadLogArchiveConfig_readsCompleteEnvironment(t *testing.T) {
	cfg, err := loadLogArchiveConfig(envFrom(logArchiveEnv()))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Equal(t, "storage-admin.internal:9090", cfg.StoragePlatformAdminAddr)
	require.Equal(t, "http://seaweedfs.example.test:8333", cfg.S3Endpoint)
	require.Equal(t, "https://hydra.example.test/oauth2/token", cfg.HydraTokenURL)
	require.Equal(t, "build-service", cfg.HydraClientID)
	require.Equal(t, "s3cret", cfg.HydraClientSecret)
}

func TestLoadLogArchiveConfig_unsetMeansDisabled(t *testing.T) {
	cfg, err := loadLogArchiveConfig(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestLoadLogArchiveConfig_partialSettingIsAnError(t *testing.T) {
	for key := range logArchiveEnv() {
		t.Run(key, func(t *testing.T) {
			env := logArchiveEnv()
			delete(env, key)

			_, err := loadLogArchiveConfig(envFrom(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func TestLoadLogArchiveConfig_rejectsMalformedURLs(t *testing.T) {
	for _, key := range []string{"BUILD_CONTROLLER_LOGS_S3_ENDPOINT", "BUILD_CONTROLLER_HYDRA_TOKEN_URL"} {
		t.Run(key, func(t *testing.T) {
			env := logArchiveEnv()
			env[key] = "not a url"

			_, err := loadLogArchiveConfig(envFrom(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func tagDeleterEnv() map[string]string {
	return map[string]string{
		"BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR": "localhost:8000",
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL":     "https://hydra.example.test/oauth2/token",
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID":     "build-service",
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET": "s3cret",
	}
}

func TestLoadTagDeleterConfig_readsCompleteEnvironment(t *testing.T) {
	cfg, err := loadTagDeleterConfig(envFrom(tagDeleterEnv()))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Equal(t, "localhost:8000", cfg.RegistryAdminAddr)
	require.Equal(t, "https://hydra.example.test/oauth2/token", cfg.HydraTokenURL)
	require.Equal(t, "build-service", cfg.HydraClientID)
	require.Equal(t, "s3cret", cfg.HydraClientSecret)
}

func TestLoadTagDeleterConfig_unsetMeansDisabled(t *testing.T) {
	cfg, err := loadTagDeleterConfig(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestLoadTagDeleterConfig_addrWithoutHydraCredentialsIsAnError(t *testing.T) {
	for _, key := range []string{"BUILD_CONTROLLER_HYDRA_TOKEN_URL", "BUILD_CONTROLLER_HYDRA_CLIENT_ID", "BUILD_CONTROLLER_HYDRA_CLIENT_SECRET"} {
		t.Run(key, func(t *testing.T) {
			env := tagDeleterEnv()
			delete(env, key)

			_, err := loadTagDeleterConfig(envFrom(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func TestLoadTagDeleterConfig_hydraWithoutAddrMeansDisabled(t *testing.T) {
	// Arrange: the Hydra client is shared with the log archive, so it alone must not enable tag cleanup.
	env := tagDeleterEnv()
	delete(env, "BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR")

	cfg, err := loadTagDeleterConfig(envFrom(env))

	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestLoadTagDeleterConfig_rejectsURLAsAddr(t *testing.T) {
	env := tagDeleterEnv()
	env["BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR"] = "http://localhost:8000"

	_, err := loadTagDeleterConfig(envFrom(env))

	require.ErrorContains(t, err, "BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR")
}

func TestLoadDigestResolver_buildsAllowListFromEnvironment(t *testing.T) {
	r, err := loadDigestResolver(envFrom(map[string]string{"PLATFORM_ALLOWED_IMAGE_REGISTRIES": " Docker.io, ghcr.io ,,"}))

	require.NoError(t, err)
	require.NotNil(t, r)
	require.Len(t, r.Allowed, 2)
	require.Contains(t, r.Allowed, "docker.io")
	require.Contains(t, r.Allowed, "ghcr.io")
}

func TestLoadDigestResolver_unsetDisablesResolver(t *testing.T) {
	r, err := loadDigestResolver(envFrom(nil))

	require.NoError(t, err)
	require.Nil(t, r)
}

func TestLoadDigestResolver_rejectsMalformedEntry(t *testing.T) {
	_, err := loadDigestResolver(envFrom(map[string]string{"PLATFORM_ALLOWED_IMAGE_REGISTRIES": "https://docker.io"}))

	require.Error(t, err)
}

func TestLoadOwnDigestResolver_needsTheRegistryTokenClient(t *testing.T) {
	r, err := loadOwnDigestResolver(envFrom(nil), "registry.example.test", nil)

	require.NoError(t, err)
	require.Nil(t, r)
}

func TestLoadOwnDigestResolver_usesTheOwnRegistryHostAndTokenClient(t *testing.T) {
	tokens := &build.RegistryTokenClient{}

	r, err := loadOwnDigestResolver(envFrom(nil), "registry.example.test", tokens)

	require.NoError(t, err)
	require.Equal(t, "registry.example.test", r.Host)
	require.Same(t, tokens, r.Tokens)
	require.False(t, r.PlainHTTP)
}

func TestLoadOwnDigestResolver_plainHTTPIsOptIn(t *testing.T) {
	r, err := loadOwnDigestResolver(envFrom(map[string]string{"BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP": "true"}), "localhost:5000", &build.RegistryTokenClient{})

	require.NoError(t, err)
	require.True(t, r.PlainHTTP)
}

func TestLoadOwnDigestResolver_rejectsNonBooleanPlainHTTP(t *testing.T) {
	_, err := loadOwnDigestResolver(envFrom(map[string]string{"BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP": "yes please"}), "localhost:5000", &build.RegistryTokenClient{})

	require.ErrorContains(t, err, "BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP")
}

func TestLoadBuildControllerConfig_normalizesTheRegistryHostLikeBuildAdmin(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_REGISTRY_HOST"] = " Registry.Example.test "

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, "registry.example.test", cfg.RegistryHost)
}

func TestLoadBuildControllerConfig_rejectsMalformedRegistryHost(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_REGISTRY_HOST"] = "https://registry.example.test"

	_, err := loadBuildControllerConfig(envFrom(env))

	require.ErrorContains(t, err, "BUILD_CONTROLLER_REGISTRY_HOST")
}

func TestLoadBuildControllerConfig_functionBuilderIsOptionalButAllOrNothing(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_IMAGE"] = "gcr.io/buildpacks/builder:google-22"
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_RUN_IMAGE"] = "gcr.io/buildpacks/google-22/run:latest"
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_UID"] = "33"
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_GID"] = "33"

	cfg, err := loadBuildControllerConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, "gcr.io/buildpacks/builder:google-22", cfg.FunctionBuildpacks.Image)
	require.Equal(t, "gcr.io/buildpacks/google-22/run:latest", cfg.FunctionBuildpacks.RunImage)
	require.Equal(t, int64(33), cfg.FunctionBuildpacks.UID)
	require.Equal(t, int64(33), cfg.FunctionBuildpacks.GID)

	delete(env, "BUILD_CONTROLLER_FUNCTION_BUILDPACKS_GID")
	_, err = loadBuildControllerConfig(envFrom(env))
	require.Error(t, err)

	cfg, err = loadBuildControllerConfig(envFrom(completeEnv()))
	require.NoError(t, err)
	require.Equal(t, build.BuildpacksProfileConfig{}, cfg.FunctionBuildpacks)
}

func TestLoadBuildControllerConfig_rejectsANonNumericFunctionBuilderUID(t *testing.T) {
	env := completeEnv()
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_IMAGE"] = "gcr.io/buildpacks/builder:google-22"
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_RUN_IMAGE"] = "gcr.io/buildpacks/google-22/run:latest"
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_UID"] = "root"
	env["BUILD_CONTROLLER_FUNCTION_BUILDPACKS_GID"] = "33"

	_, err := loadBuildControllerConfig(envFrom(env))

	require.ErrorContains(t, err, "BUILD_CONTROLLER_FUNCTION_BUILDPACKS_UID")
}
