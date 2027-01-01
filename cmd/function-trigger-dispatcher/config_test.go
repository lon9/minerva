package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func requiredEnv() map[string]string {
	return map[string]string{
		"FUNCTION_TRIGGER_DISPATCHER_PUBSUB_ADDR":         "pubsub:8080",
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_TOKEN_URL":     "http://hydra/oauth2/token",
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_ID":     "id",
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_SECRET": "secret",
	}
}

func TestLoadConfig_appliesDefaults(t *testing.T) {
	cfg, err := loadConfig(env(requiredEnv()))
	require.NoError(t, err)
	require.Equal(t, defaultSyncInterval, cfg.SyncInterval)
	require.Equal(t, time.Hour, cfg.CredentialTTL)
}

func TestLoadConfig_requiresPubSubAddrAndHydra(t *testing.T) {
	for key := range requiredEnv() {
		m := requiredEnv()
		delete(m, key)
		_, err := loadConfig(env(m))
		require.ErrorContains(t, err, key)
	}
}

func TestLoadConfig_rejectsABadDurationAndARenewWindowThatLeavesNoUse(t *testing.T) {
	m := requiredEnv()
	m["FUNCTION_TRIGGER_DISPATCHER_SYNC_INTERVAL"] = "soon"
	_, err := loadConfig(env(m))
	require.ErrorContains(t, err, "FUNCTION_TRIGGER_DISPATCHER_SYNC_INTERVAL")

	m = requiredEnv()
	m["FUNCTION_TRIGGER_DISPATCHER_CREDENTIAL_TTL"] = "10m"
	_, err = loadConfig(env(m))
	require.ErrorContains(t, err, "RENEW_BEFORE")
}

func TestLoadConfig_callAddrIsUnsetByDefault(t *testing.T) {
	cfg, err := loadConfig(env(requiredEnv()))
	require.NoError(t, err)
	require.Empty(t, cfg.CallAddr)
}

func TestLoadConfig_acceptsAHostPortCallAddr(t *testing.T) {
	m := requiredEnv()
	m["FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR"] = " localhost:18080 "
	cfg, err := loadConfig(env(m))
	require.NoError(t, err)
	require.Equal(t, "localhost:18080", cfg.CallAddr)
}

func TestLoadConfig_rejectsACallAddrThatIsNotHostPort(t *testing.T) {
	for _, bad := range []string{"localhost", ":8080", "localhost:0", "localhost:70000", "http://localhost:8080"} {
		m := requiredEnv()
		m["FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR"] = bad
		_, err := loadConfig(env(m))
		require.ErrorContains(t, err, "FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR", bad)
	}
}

func TestLoadConfig_MetricsAddrDefaultsAndIsOverridable(t *testing.T) {
	// Arrange
	m := requiredEnv()

	// Act
	def, err := loadConfig(env(m))
	require.NoError(t, err)
	m["FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR"] = ":9999"
	custom, err := loadConfig(env(m))
	require.NoError(t, err)

	// Assert
	require.Equal(t, ":8127", def.MetricsAddr)
	require.Equal(t, ":9999", custom.MetricsAddr)
}

func TestLoadConfig_PlatformCAAndNATSTLSFirstAreOffByDefaultAndReadWhenSet(t *testing.T) {
	// Arrange
	m := requiredEnv()

	// Act
	def, err := loadConfig(env(m))
	require.NoError(t, err)
	m["FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE"] = "/etc/minerva/platform-ca/ca.crt"
	m["FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST"] = "true"
	set, err := loadConfig(env(m))
	require.NoError(t, err)

	// Assert
	require.Empty(t, def.PlatformCAFile)
	require.False(t, def.NATSTLSFirst)
	require.Equal(t, "/etc/minerva/platform-ca/ca.crt", set.PlatformCAFile)
	require.True(t, set.NATSTLSFirst)
}

func TestLoadConfig_rejectsANATSTLSFirstThatIsNotABoolean(t *testing.T) {
	m := requiredEnv()
	m["FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST"] = "yes please"
	_, err := loadConfig(env(m))
	require.ErrorContains(t, err, "FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST")
}
