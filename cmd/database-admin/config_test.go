package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/workloadobs"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// requiredEnv is every variable database-admin cannot start without.
func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"DATABASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:9100",
		"DATABASE_ADMIN_PROJECT_ADDR":            "http://localhost:8080",
		"DATABASE_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"DATABASE_ADMIN_HYDRA_CLIENT_ID":         "database",
		"DATABASE_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresTheProjectIAMAndHydraVariables(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(map[string]string{}))

	// Assert
	require.Error(t, err)
	for _, name := range []string{
		"DATABASE_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "DATABASE_ADMIN_PROJECT_ADDR",
		"DATABASE_ADMIN_HYDRA_TOKEN_URL", "DATABASE_ADMIN_HYDRA_CLIENT_ID", "DATABASE_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8119", cfg.HTTPAddr)
	require.Equal(t, ":8120", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "database", cfg.AuditSourceService)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Equal(t, database.DefaultLimits, cfg.Limits, "the per-project limits default to the service's own")
	require.Empty(t, cfg.AuditWriterAddr, "audit recording is off unless configured")
	require.Empty(t, cfg.ProjectPlatformAdminAddr, "quota is off unless configured")
	require.Empty(t, cfg.StorageClass, "volume expansion is checked against the cluster's default class")
}

func TestLoadConfig_AcceptsOptionalAddressOverrides(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"DATABASE_ADMIN_AUDIT_WRITER_ADDR":           "localhost:9096",
		"DATABASE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "localhost:8002",
		"DATABASE_ADMIN_HTTP_ADDR":                   ":9000",
		"DATABASE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR":  ":9001",
		"DATABASE_ADMIN_STORAGE_CLASS":               "fast",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "localhost:9096", cfg.AuditWriterAddr)
	require.Equal(t, "localhost:8002", cfg.ProjectPlatformAdminAddr)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "fast", cfg.StorageClass)
}

func TestLoadConfig_OverridesEachLimitSeparately(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"DATABASE_ADMIN_MAX_DATABASES":         "3",
		"DATABASE_ADMIN_MAX_TOTAL_STORAGE_GB":  "120",
		"DATABASE_ADMIN_MAX_HIGH_AVAILABILITY": "1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, database.Limits{MaxDatabases: 3, MaxTotalStorageGB: 120, MaxHighAvailability: 1}, cfg.Limits)

	only, err := loadConfig(envFrom(requiredEnv(map[string]string{"DATABASE_ADMIN_MAX_DATABASES": "2"})))
	require.NoError(t, err)
	require.Equal(t, database.Limits{
		MaxDatabases:        2,
		MaxTotalStorageGB:   database.DefaultLimits.MaxTotalStorageGB,
		MaxHighAvailability: database.DefaultLimits.MaxHighAvailability,
	}, only.Limits)
}

func TestLoadConfig_RejectsALimitThatIsNotAPositiveInteger(t *testing.T) {
	for _, name := range []string{"DATABASE_ADMIN_MAX_DATABASES", "DATABASE_ADMIN_MAX_TOTAL_STORAGE_GB", "DATABASE_ADMIN_MAX_HIGH_AVAILABILITY"} {
		for _, raw := range []string{"many", "0", "-1", "2.5"} {
			// Act
			_, err := loadConfig(envFrom(requiredEnv(map[string]string{name: raw})))

			// Assert: a zero limit would refuse every Database, which is never what a typo meant.
			require.ErrorContains(t, err, name, raw)
		}
	}
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Act & Assert: an unused audit setting must not block startup.
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"DATABASE_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"})))
	require.NoError(t, err)

	_, err = loadConfig(envFrom(requiredEnv(map[string]string{
		"DATABASE_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name",
		"DATABASE_ADMIN_AUDIT_WRITER_ADDR":    "localhost:9096",
	})))
	require.ErrorContains(t, err, "DATABASE_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_ParsesShutdownTimeout(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"DATABASE_ADMIN_SHUTDOWN_TIMEOUT": "45s"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)
	for _, raw := range []string{"soon", "-5s", "0s"} {
		_, err = loadConfig(envFrom(requiredEnv(map[string]string{"DATABASE_ADMIN_SHUTDOWN_TIMEOUT": raw})))
		require.ErrorContains(t, err, "DATABASE_ADMIN_SHUTDOWN_TIMEOUT", raw)
	}
}

func TestLoadConfig_UsageIsOffUnlessEnabled(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.False(t, cfg.UsageEnabled)
}

func TestLoadConfig_UsageReadsTheClusterPrometheusByDefault(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"DATABASE_ADMIN_USAGE_ENABLED": "true"})))

	// Assert
	require.NoError(t, err)
	require.True(t, cfg.UsageEnabled)
	require.Equal(t, workloadobs.ProxyTarget{Namespace: "monitoring", Service: "prometheus", Port: "9090"}, cfg.Prometheus)
}

func TestLoadConfig_UsageAcceptsAPrometheusOverride(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"DATABASE_ADMIN_USAGE_ENABLED":        "true",
		"DATABASE_ADMIN_PROMETHEUS_NAMESPACE": "obs",
		"DATABASE_ADMIN_PROMETHEUS_SERVICE":   "prom",
		"DATABASE_ADMIN_PROMETHEUS_PORT":      "9091",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, workloadobs.ProxyTarget{Namespace: "obs", Service: "prom", Port: "9091"}, cfg.Prometheus)
}

func TestLoadConfig_RejectsAPrometheusTargetThatCouldEscapeTheServiceProxyPath(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"namespace": {"DATABASE_ADMIN_PROMETHEUS_NAMESPACE": "a/b"},
		"service":   {"DATABASE_ADMIN_PROMETHEUS_SERVICE": "prom?x=1"},
		"port":      {"DATABASE_ADMIN_PROMETHEUS_PORT": "90/90"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env["DATABASE_ADMIN_USAGE_ENABLED"] = "true"

			// Act
			_, err := loadConfig(envFrom(requiredEnv(env)))

			// Assert
			require.ErrorContains(t, err, "DATABASE_ADMIN_PROMETHEUS_")
		})
	}
}

func TestLoadConfig_RejectsAnUnparsableUsageFlag(t *testing.T) {
	// Act
	_, err := loadConfig(envFrom(requiredEnv(map[string]string{"DATABASE_ADMIN_USAGE_ENABLED": "yes please"})))

	// Assert
	require.ErrorContains(t, err, "DATABASE_ADMIN_USAGE_ENABLED")
}
