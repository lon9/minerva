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

// requiredEnv is every variable routing-admin cannot start without.
func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"ROUTING_ADMIN_DATABASE_URL":        "postgres://localhost/routing",
		"ROUTING_ADMIN_PROJECT_ADDR":        "http://localhost:8080",
		"ROUTING_ADMIN_HYDRA_TOKEN_URL":     "http://localhost:4444/oauth2/token",
		"ROUTING_ADMIN_HYDRA_CLIENT_ID":     "routing",
		"ROUTING_ADMIN_HYDRA_CLIENT_SECRET": "secret",
		"PLATFORM_APPS_BASE_DOMAIN":         "apps.minerva.example",
		"ROUTING_DNS_RESOLVERS":             "1.1.1.1, 8.8.8.8:53",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresDatabaseProjectHydraAndDNSVariables(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.Error(t, err)
	for _, name := range []string{
		"ROUTING_ADMIN_DATABASE_URL", "ROUTING_ADMIN_PROJECT_ADDR",
		"ROUTING_ADMIN_HYDRA_TOKEN_URL", "ROUTING_ADMIN_HYDRA_CLIENT_ID", "ROUTING_ADMIN_HYDRA_CLIENT_SECRET",
		"PLATFORM_APPS_BASE_DOMAIN", "ROUTING_DNS_RESOLVERS",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaultsAndParsesLists(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"ROUTING_RESERVED_DOMAINS": "console.minerva.example, api.minerva.example,",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, defaultHTTPAddr, cfg.HTTPAddr)
	require.Equal(t, defaultServiceOperatorHTTPAddr, cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "letsencrypt.org", cfg.IssuerAllowedCAA)
	require.Equal(t, defaultVerifyInterval, cfg.VerifyInterval)
	require.Equal(t, defaultSyncInterval, cfg.SyncInterval)
	require.Equal(t, defaultSweepInterval, cfg.SweepInterval)
	require.Equal(t, defaultShutdownTimeout, cfg.ShutdownTimeout)
	require.Equal(t, []string{"1.1.1.1", "8.8.8.8:53"}, cfg.DNSResolvers)
	require.Equal(t, []string{"console.minerva.example", "api.minerva.example"}, cfg.ReservedDomains)
	require.Equal(t, "routing-probe.apps.minerva.example", cfg.ProbeHost())
}

func TestLoadConfig_RejectsMalformedNumericAndDurationSettings(t *testing.T) {
	tests := map[string]map[string]string{
		"verify interval":      {"ROUTING_ADMIN_VERIFY_INTERVAL": "soon"},
		"zero interval":        {"ROUTING_ADMIN_VERIFY_INTERVAL": "0s"},
		"shutdown timeout":     {"ROUTING_ADMIN_SHUTDOWN_TIMEOUT": "-1s"},
		"database connections": {"ROUTING_ADMIN_DATABASE_MAX_CONNS": "zero"},
	}
	for name, extra := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := loadConfig(envFrom(requiredEnv(extra)))

			// Assert
			require.Error(t, err)
		})
	}
}

func TestLoadConfig_ParsesDurations(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"ROUTING_ADMIN_VERIFY_INTERVAL": "5s", "ROUTING_ADMIN_SHUTDOWN_TIMEOUT": "40s",
		"ROUTING_ADMIN_SYNC_INTERVAL": "7s", "ROUTING_ADMIN_SWEEP_INTERVAL": "3m",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 5*time.Second, cfg.VerifyInterval)
	require.Equal(t, 40*time.Second, cfg.ShutdownTimeout)
	require.Equal(t, 7*time.Second, cfg.SyncInterval)
	require.Equal(t, 3*time.Minute, cfg.SweepInterval)
}

func TestLoadConfig_AuditIsOffByDefaultAndUsesTheRoutingSourceService(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.AuditWriterAddr)
	require.Equal(t, "routing", cfg.AuditSourceService)
	require.Equal(t, "00000000-0000-0000-0000-000000000000", cfg.InternalProjectID)
}

func TestLoadConfig_RejectsAnInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Act
	_, errOff := loadConfig(envFrom(requiredEnv(map[string]string{"ROUTING_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"})))
	_, errOn := loadConfig(envFrom(requiredEnv(map[string]string{
		"ROUTING_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name", "ROUTING_ADMIN_AUDIT_WRITER_ADDR": "localhost:9100",
	})))

	// Assert
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "ROUTING_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_NotificationsAreOffByDefaultAndUseTheRoutingSourceService(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.NotificationWorkerAddr)
	require.Equal(t, "routing", cfg.NotificationSourceService)
}

func TestLoadConfig_RejectsAnInvalidNotificationSourceServiceOnlyWhenNotificationsAreOn(t *testing.T) {
	// Act
	_, errOff := loadConfig(envFrom(requiredEnv(map[string]string{"ROUTING_ADMIN_NOTIFICATION_SOURCE_SERVICE": "Bad Name"})))
	_, errOn := loadConfig(envFrom(requiredEnv(map[string]string{
		"ROUTING_ADMIN_NOTIFICATION_SOURCE_SERVICE": "Bad Name", "ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR": "localhost:9101",
	})))

	// Assert
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "ROUTING_ADMIN_NOTIFICATION_SOURCE_SERVICE")
}
