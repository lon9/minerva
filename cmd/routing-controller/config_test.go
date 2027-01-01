package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfig_defaultsWhenEnvironmentIsEmpty(t *testing.T) {
	cfg := loadConfig(envFrom(nil))

	require.Equal(t, defaultMetricsAddr, cfg.MetricsAddr)
	require.Empty(t, cfg.IssuerName, "unset issuer defers to the reconciler's default")
}

func TestLoadConfig_readsOverrides(t *testing.T) {
	cfg := loadConfig(envFrom(map[string]string{
		"ROUTING_CONTROLLER_METRICS_ADDR": ":9999",
		"ROUTING_CONTROLLER_ISSUER_NAME":  " pebble-http01 ",
	}))

	require.Equal(t, ":9999", cfg.MetricsAddr)
	require.Equal(t, "pebble-http01", cfg.IssuerName)
}
