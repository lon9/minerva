package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// requiredEnv is every variable metering-admin cannot start without.
func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"METERING_ADMIN_DATABASE_URL":                "postgres://u:p@localhost:5432/metering",
		"METERING_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "localhost:8001",
		"METERING_ADMIN_HYDRA_TOKEN_URL":             "http://localhost:4444/oauth2/token",
		"METERING_ADMIN_HYDRA_CLIENT_ID":             "metering",
		"METERING_ADMIN_HYDRA_CLIENT_SECRET":         "secret",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresTheDatabaseProjectAndHydraVariables(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.Error(t, err)
	for _, name := range []string{
		"METERING_ADMIN_DATABASE_URL", "METERING_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR",
		"METERING_ADMIN_HYDRA_TOKEN_URL", "METERING_ADMIN_HYDRA_CLIENT_ID", "METERING_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8123", cfg.HTTPAddr)
	require.Equal(t, ":8124", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, int32(5), cfg.DatabaseMaxConns)
	require.Equal(t, 10*time.Minute, cfg.TickInterval)
	require.Equal(t, 72*time.Hour, cfg.Horizon)
	require.Equal(t, 3*time.Hour, cfg.LateWindow)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Empty(t, cfg.SourceAddrs, "a source with no address is not collected")
}

func TestLoadConfig_ReadsEachSourceAddress(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"METERING_ADMIN_WORKLOADOBS_USAGE_ADDR": "workloadobs-usage.localtest.me:8001",
		"METERING_ADMIN_DATABASE_USAGE_ADDR":    "database-usage.localtest.me:8001",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"workloadobs": "workloadobs-usage.localtest.me:8001",
		"database":    "database-usage.localtest.me:8001",
	}, cfg.SourceAddrs)
}

func TestLoadConfig_RejectsBadDurationsAndConnectionCounts(t *testing.T) {
	cases := map[string]map[string]string{
		"tick not a duration":      {"METERING_ADMIN_TICK_INTERVAL": "soon"},
		"tick not positive":        {"METERING_ADMIN_TICK_INTERVAL": "0s"},
		"horizon not positive":     {"METERING_ADMIN_BACKFILL_HORIZON": "-1h"},
		"late window not positive": {"METERING_ADMIN_LATE_WINDOW": "0"},
		"shutdown not positive":    {"METERING_ADMIN_SHUTDOWN_TIMEOUT": "0s"},
		"max conns not a number":   {"METERING_ADMIN_DATABASE_MAX_CONNS": "many"},
		"max conns not positive":   {"METERING_ADMIN_DATABASE_MAX_CONNS": "0"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := loadConfig(envFrom(requiredEnv(extra)))

			// Assert
			require.Error(t, err)
			for key := range extra {
				require.ErrorContains(t, err, key)
			}
		})
	}
}

func TestLoadConfig_AcceptsOverrides(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"METERING_ADMIN_HTTP_ADDR":                  ":9000",
		"METERING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR": ":9001",
		"METERING_ADMIN_TICK_INTERVAL":              "1m",
		"METERING_ADMIN_BACKFILL_HORIZON":           "24h",
		"METERING_ADMIN_LATE_WINDOW":                "2h",
		"METERING_ADMIN_DATABASE_MAX_CONNS":         "9",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, time.Minute, cfg.TickInterval)
	require.Equal(t, 24*time.Hour, cfg.Horizon)
	require.Equal(t, 2*time.Hour, cfg.LateWindow)
	require.Equal(t, int32(9), cfg.DatabaseMaxConns)
}

func TestLoadConfig_AuditRecordingIsOffUnlessAnAddressIsSet(t *testing.T) {
	// Act
	off, errOff := loadConfig(envFrom(requiredEnv(nil)))
	on, errOn := loadConfig(envFrom(requiredEnv(map[string]string{"METERING_ADMIN_AUDIT_WRITER_ADDR": "localhost:9096"})))

	// Assert
	require.NoError(t, errOff)
	require.NoError(t, errOn)
	require.Empty(t, off.AuditWriterAddr)
	require.Equal(t, "metering", off.AuditSourceService)
	require.Equal(t, "localhost:9096", on.AuditWriterAddr)
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Act
	_, errOff := loadConfig(envFrom(requiredEnv(map[string]string{"METERING_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"})))
	_, errOn := loadConfig(envFrom(requiredEnv(map[string]string{
		"METERING_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name", "METERING_ADMIN_AUDIT_WRITER_ADDR": "localhost:9096"})))

	// Assert: an unused audit setting must not block startup.
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "METERING_ADMIN_AUDIT_SOURCE_SERVICE")
}
