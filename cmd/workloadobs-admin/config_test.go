package main

import (
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/workloadobs"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// requiredEnv is every variable workloadobs-admin cannot start without.
func requiredEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"WORKLOADOBS_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:9100",
		"WORKLOADOBS_ADMIN_PROJECT_ADDR":            "http://localhost:8080",
		"WORKLOADOBS_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"WORKLOADOBS_ADMIN_HYDRA_CLIENT_ID":         "workloadobs",
		"WORKLOADOBS_ADMIN_HYDRA_CLIENT_SECRET":     "secret",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfig_RequiresTheProjectIAMAndHydraVariables(t *testing.T) {
	_, err := loadConfig(envFrom(map[string]string{}))

	require.Error(t, err)
	for _, name := range []string{
		"WORKLOADOBS_ADMIN_IAM_PLATFORM_ADMIN_ADDR", "WORKLOADOBS_ADMIN_PROJECT_ADDR",
		"WORKLOADOBS_ADMIN_HYDRA_TOKEN_URL", "WORKLOADOBS_ADMIN_HYDRA_CLIENT_ID", "WORKLOADOBS_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	// Act
	cfg, err := loadConfig(envFrom(requiredEnv(nil)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, ":8109", cfg.HTTPAddr)
	require.Equal(t, ":8110", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Equal(t, workloadobs.ProxyTarget{Namespace: "monitoring", Service: "victorialogs", Port: "9428"}, cfg.VictoriaLogs)
	require.Equal(t, workloadobs.ProxyTarget{Namespace: "monitoring", Service: "prometheus", Port: "9090"}, cfg.Prometheus)
	require.Equal(t, workloadobs.DefaultLimits(), cfg.Limits)
}

func TestLoadConfig_AcceptsBackendAndAddressOverrides(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"WORKLOADOBS_ADMIN_HTTP_ADDR":                  ":9000",
		"WORKLOADOBS_ADMIN_SERVICE_OPERATOR_HTTP_ADDR": ":9001",
		"WORKLOADOBS_ADMIN_VICTORIALOGS_NAMESPACE":     "obs",
		"WORKLOADOBS_ADMIN_VICTORIALOGS_SERVICE":       "vl",
		"WORKLOADOBS_ADMIN_VICTORIALOGS_PORT":          "9999",
		"WORKLOADOBS_ADMIN_PROMETHEUS_NAMESPACE":       "obs",
		"WORKLOADOBS_ADMIN_PROMETHEUS_SERVICE":         "prom",
		"WORKLOADOBS_ADMIN_PROMETHEUS_PORT":            "9091",
	})))

	require.NoError(t, err)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, workloadobs.ProxyTarget{Namespace: "obs", Service: "vl", Port: "9999"}, cfg.VictoriaLogs)
	require.Equal(t, workloadobs.ProxyTarget{Namespace: "obs", Service: "prom", Port: "9091"}, cfg.Prometheus)
}

func TestLoadConfig_RejectsBackendNamesThatCouldEscapeTheProxyPath(t *testing.T) {
	// The three parts are placed into the apiserver proxy path, so a "/" or "?"
	// would reach a different Service than the RBAC allows.
	for _, env := range []map[string]string{
		{"WORKLOADOBS_ADMIN_VICTORIALOGS_NAMESPACE": "a/b"},
		{"WORKLOADOBS_ADMIN_VICTORIALOGS_SERVICE": "vl?x"},
		{"WORKLOADOBS_ADMIN_PROMETHEUS_PORT": "90 90"},
		{"WORKLOADOBS_ADMIN_PROMETHEUS_SERVICE": "../x"},
	} {
		_, err := loadConfig(envFrom(requiredEnv(env)))
		require.Error(t, err, env)
	}
}

func TestLoadConfig_OverridesLimits(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"WORKLOADOBS_ADMIN_LOG_MAX_LINES":      "500",
		"WORKLOADOBS_ADMIN_LOG_MAX_RANGE":      "12h",
		"WORKLOADOBS_ADMIN_QUERY_TIMEOUT":      "5s",
		"WORKLOADOBS_ADMIN_FOLLOW_MAX":         "5m",
		"WORKLOADOBS_ADMIN_FOLLOW_PER_PROJECT": "2",
		"WORKLOADOBS_ADMIN_METRICS_MAX_RANGE":  "48h",
		"WORKLOADOBS_ADMIN_METRICS_MIN_STEP":   "30s",
	})))

	require.NoError(t, err)
	require.Equal(t, 500, cfg.Limits.LogMaxLines)
	require.Equal(t, 12*time.Hour, cfg.Limits.LogMaxRange)
	require.Equal(t, 5*time.Second, cfg.Limits.QueryTimeout)
	require.Equal(t, 5*time.Minute, cfg.Limits.FollowMaxDuration)
	require.Equal(t, 2, cfg.Limits.FollowPerProject)
	require.Equal(t, 48*time.Hour, cfg.Limits.MetricsMaxRange)
	require.Equal(t, 30*time.Second, cfg.Limits.MetricsMinStep)
}

func TestLoadConfig_RejectsNonPositiveOrUnparsableLimits(t *testing.T) {
	for name, value := range map[string]string{
		"WORKLOADOBS_ADMIN_LOG_MAX_LINES":      "0",
		"WORKLOADOBS_ADMIN_LOG_MAX_RANGE":      "soon",
		"WORKLOADOBS_ADMIN_QUERY_TIMEOUT":      "-1s",
		"WORKLOADOBS_ADMIN_FOLLOW_PER_PROJECT": "-3",
		"WORKLOADOBS_ADMIN_METRICS_MIN_STEP":   "0s",
	} {
		_, err := loadConfig(envFrom(requiredEnv(map[string]string{name: value})))
		require.ErrorContains(t, err, name, value)
	}
}

func TestLoadConfig_ParsesShutdownTimeout(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{"WORKLOADOBS_ADMIN_SHUTDOWN_TIMEOUT": "45s"})))
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)

	for _, raw := range []string{"soon", "-5s", "0s"} {
		_, err = loadConfig(envFrom(requiredEnv(map[string]string{"WORKLOADOBS_ADMIN_SHUTDOWN_TIMEOUT": raw})))
		require.ErrorContains(t, err, "WORKLOADOBS_ADMIN_SHUTDOWN_TIMEOUT", raw)
	}
}

func TestLoadConfig_LowersTheLogDefaultsToALoweredMaximum(t *testing.T) {
	cfg, err := loadConfig(envFrom(requiredEnv(map[string]string{
		"WORKLOADOBS_ADMIN_LOG_MAX_LINES": "20",
		"WORKLOADOBS_ADMIN_LOG_MAX_RANGE": "10m",
	})))

	require.NoError(t, err)
	require.Equal(t, 20, cfg.Limits.LogDefaultLines)
	require.Equal(t, 10*time.Minute, cfg.Limits.LogDefaultRange)
}

func TestLoadConfig_AuditRecordingIsOffUnlessTheWriterAddrIsSet(t *testing.T) {
	// Act
	off, errOff := loadConfig(envFrom(requiredEnv(nil)))
	on, errOn := loadConfig(envFrom(requiredEnv(map[string]string{"WORKLOADOBS_ADMIN_AUDIT_WRITER_ADDR": "localhost:9096"})))

	// Assert
	require.NoError(t, errOff)
	require.NoError(t, errOn)
	require.Empty(t, off.AuditWriterAddr)
	require.Equal(t, "localhost:9096", on.AuditWriterAddr)
	require.Equal(t, "workloadobs", on.AuditSourceService)
}

func TestLoadConfig_RejectsAnInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Act
	_, errOff := loadConfig(envFrom(requiredEnv(map[string]string{"WORKLOADOBS_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"})))
	_, errOn := loadConfig(envFrom(requiredEnv(map[string]string{
		"WORKLOADOBS_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name", "WORKLOADOBS_ADMIN_AUDIT_WRITER_ADDR": "localhost:9096"})))

	// Assert: an unused audit setting must not block startup.
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "WORKLOADOBS_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_WorkloadCheckAddressesAreSetTogetherOrNotAtAll(t *testing.T) {
	// Arrange
	both := requiredEnv(map[string]string{
		"WORKLOADOBS_ADMIN_APPLICATION_PLATFORM_ADDR": "localhost:8001",
		"WORKLOADOBS_ADMIN_FUNCTION_PLATFORM_ADDR":    "localhost:8001",
	})
	onlyApp := requiredEnv(map[string]string{"WORKLOADOBS_ADMIN_APPLICATION_PLATFORM_ADDR": "localhost:8001"})

	// Act
	cfgBoth, errBoth := loadConfig(envFrom(both))
	cfgNone, errNone := loadConfig(envFrom(requiredEnv(nil)))
	_, errOne := loadConfig(envFrom(onlyApp))

	// Assert
	require.NoError(t, errBoth)
	require.Equal(t, "localhost:8001", cfgBoth.FunctionPlatformAddr)
	require.NoError(t, errNone)
	require.Empty(t, cfgNone.ApplicationPlatformAddr)
	require.ErrorContains(t, errOne, "must be set together")
}
