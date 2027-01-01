package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func completeEnv() map[string]string {
	return map[string]string{}
}

func TestLoadConfig_parsesCompleteEnvironmentWithDefaults(t *testing.T) {
	// Arrange
	env := completeEnv()

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.Zero(t, cfg.DeletionGracePeriod, "unset grace period defers to the reconciler's default")
	require.Equal(t, defaultMetricsAddr, cfg.MetricsAddr)
	require.Equal(t, defaultUsageHTTPAddr, cfg.UsageHTTPAddr)
}

func TestLoadConfig_usageListenerDoesNotCollideWithTheMetricsListener(t *testing.T) {
	// Arrange & Act
	cfg, err := loadConfig(envFrom(completeEnv()))

	// Assert
	require.NoError(t, err)
	require.NotEqual(t, cfg.MetricsAddr, cfg.UsageHTTPAddr)
}

func TestLoadConfig_acceptsOverrides(t *testing.T) {
	// Arrange
	env := completeEnv()
	env["STORAGE_CONTROLLER_DELETION_GRACE_PERIOD"] = "24h"
	env["STORAGE_CONTROLLER_METRICS_ADDR"] = ":9999"
	env["STORAGE_CONTROLLER_USAGE_HTTP_ADDR"] = ":9998"

	// Act
	cfg, err := loadConfig(envFrom(env))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 24*time.Hour, cfg.DeletionGracePeriod)
	require.Equal(t, ":9999", cfg.MetricsAddr)
	require.Equal(t, ":9998", cfg.UsageHTTPAddr)
}

func TestLoadConfig_rejectsInvalidGracePeriod(t *testing.T) {
	for name, raw := range map[string]string{"unparseable": "soon", "zero": "0s", "negative": "-1h"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := completeEnv()
			env["STORAGE_CONTROLLER_DELETION_GRACE_PERIOD"] = raw

			// Act
			_, err := loadConfig(envFrom(env))

			// Assert
			require.ErrorContains(t, err, "STORAGE_CONTROLLER_DELETION_GRACE_PERIOD")
		})
	}
}

func TestNewUsageMux_ServesOnlyUsageSource(t *testing.T) {
	// Arrange
	mux := newUsageMux(connecttest.ProbeServer("/paas.metering.v1.UsageSourceService/GetSnapshot"))
	status := func(path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, connecttest.RPCRequest(path))
		return rec.Code
	}

	// Act & Assert
	require.Equal(t, http.StatusOK, status("/paas.metering.v1.UsageSourceService/GetSnapshot"))
	require.Equal(t, http.StatusNotFound, status("/metrics"))
	require.Equal(t, http.StatusNotFound, status("/paas.storage.v1.StorageService/ListBuckets"))
}
