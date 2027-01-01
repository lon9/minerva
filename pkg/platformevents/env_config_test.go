package platformevents_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/platformevents"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestSenderConfigFromEnv_isOffWithoutAWorkerAddress(t *testing.T) {
	// Arrange
	getenv := envFrom(map[string]string{})

	// Act
	cfg, err := platformevents.SenderConfigFromEnv(getenv, "BUILD_CONTROLLER", "build-controller")

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.WorkerAddr)
	require.Equal(t, "build-controller", cfg.SourceService)
}

func TestSenderConfigFromEnv_requiresEveryHydraVariableWhenOn(t *testing.T) {
	// Arrange
	getenv := envFrom(map[string]string{"BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR": "localhost:9097"})

	// Act
	_, err := platformevents.SenderConfigFromEnv(getenv, "BUILD_CONTROLLER", "build-controller")

	// Assert
	require.Error(t, err)
	for _, name := range []string{"BUILD_CONTROLLER_HYDRA_TOKEN_URL", "BUILD_CONTROLLER_HYDRA_CLIENT_ID", "BUILD_CONTROLLER_HYDRA_CLIENT_SECRET"} {
		require.ErrorContains(t, err, name)
	}
}

func TestSenderConfigFromEnv_readsACompleteConfigurationAndChecksTheSourceName(t *testing.T) {
	// Arrange
	env := map[string]string{
		"BUILD_CONTROLLER_NOTIFICATION_WORKER_ADDR": "localhost:9097",
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL":          "http://localhost:4444/oauth2/token",
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID":          "build-controller",
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET":      "secret",
	}

	// Act
	cfg, err := platformevents.SenderConfigFromEnv(envFrom(env), "BUILD_CONTROLLER", "build-controller")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "localhost:9097", cfg.WorkerAddr)
	require.Equal(t, "build-controller", cfg.ClientID)
	require.Equal(t, "build-controller", cfg.SourceService)

	env["BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE"] = "Bad Name"
	_, err = platformevents.SenderConfigFromEnv(envFrom(env), "BUILD_CONTROLLER", "build-controller")
	require.ErrorContains(t, err, "BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE")
}

func TestSenderConfigFromEnv_sourceServiceCanBeOverridden(t *testing.T) {
	// Arrange
	getenv := envFrom(map[string]string{"BUILD_CONTROLLER_NOTIFICATION_SOURCE_SERVICE": "build-controller-eu"})

	// Act
	cfg, err := platformevents.SenderConfigFromEnv(getenv, "BUILD_CONTROLLER", "build-controller")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "build-controller-eu", cfg.SourceService)
}

func TestSenderConfigFromEnv_readsThePlatformCAFile(t *testing.T) {
	// Arrange
	env := envFrom(map[string]string{"BUILD_CONTROLLER_PLATFORM_CA_FILE": "/etc/minerva/platform-ca/ca.crt"})

	// Act
	cfg, err := platformevents.SenderConfigFromEnv(env, "BUILD_CONTROLLER", "build")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CAFile != "/etc/minerva/platform-ca/ca.crt" {
		t.Errorf("CAFile = %q", cfg.CAFile)
	}
}
