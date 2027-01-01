package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfig_AppliesDefaults(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Equal(t, ":8101", cfg.HTTPAddr)
	require.Equal(t, ":8102", cfg.ServiceOperatorHTTPAddr)
	require.Equal(t, "/tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	require.Equal(t, "localhost:9095", cfg.AuthzFallbackAddr)
	require.Equal(t, "storage", cfg.AuditSourceService)
	require.Equal(t, 20*time.Second, cfg.ShutdownTimeout)
	require.Empty(t, cfg.AuditWriterAddr, "audit recording is off unless configured")
	require.Equal(t, 50, cfg.MaxBucketsPerProject)
}

func TestLoadConfig_ParsesMaxBucketsPerProject(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT": "120"}))

	require.NoError(t, err)
	require.Equal(t, 120, cfg.MaxBucketsPerProject)
}

func TestLoadConfig_RejectsInvalidMaxBucketsPerProject(t *testing.T) {
	for _, raw := range []string{"0", "-3", "many"} {
		_, err := loadConfig(envFrom(map[string]string{"STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT": raw}))

		require.ErrorContains(t, err, "STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT", raw)
	}
}

func TestLoadConfig_AuditOnRequiresEveryHydraVariable(t *testing.T) {
	_, err := loadConfig(envFrom(map[string]string{"STORAGE_ADMIN_AUDIT_WRITER_ADDR": "localhost:9096"}))

	require.Error(t, err)
	for _, name := range []string{"STORAGE_ADMIN_HYDRA_TOKEN_URL", "STORAGE_ADMIN_HYDRA_CLIENT_ID", "STORAGE_ADMIN_HYDRA_CLIENT_SECRET"} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AcceptsAuditWithHydraVariables(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{
		"STORAGE_ADMIN_AUDIT_WRITER_ADDR":          "localhost:9096",
		"STORAGE_ADMIN_HYDRA_TOKEN_URL":            "http://localhost:4444/oauth2/token",
		"STORAGE_ADMIN_HYDRA_CLIENT_ID":            "storage",
		"STORAGE_ADMIN_HYDRA_CLIENT_SECRET":        "secret",
		"STORAGE_ADMIN_HTTP_ADDR":                  ":9000",
		"STORAGE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR": ":9001",
	}))

	require.NoError(t, err)
	require.Equal(t, "localhost:9096", cfg.AuditWriterAddr)
	require.Equal(t, ":9000", cfg.HTTPAddr)
	require.Equal(t, ":9001", cfg.ServiceOperatorHTTPAddr)
}

func TestLoadConfig_RejectsInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	bad := map[string]string{"STORAGE_ADMIN_AUDIT_SOURCE_SERVICE": "Bad Name"}
	_, err := loadConfig(envFrom(bad))
	require.NoError(t, err, "an unused audit setting must not block startup")

	bad["STORAGE_ADMIN_AUDIT_WRITER_ADDR"] = "localhost:9096"
	bad["STORAGE_ADMIN_HYDRA_TOKEN_URL"] = "http://h"
	bad["STORAGE_ADMIN_HYDRA_CLIENT_ID"] = "id"
	bad["STORAGE_ADMIN_HYDRA_CLIENT_SECRET"] = "s"
	_, err = loadConfig(envFrom(bad))
	require.ErrorContains(t, err, "STORAGE_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_ParsesShutdownTimeout(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{"STORAGE_ADMIN_SHUTDOWN_TIMEOUT": "45s"}))
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)

	for _, raw := range []string{"soon", "-5s", "0s"} {
		_, err = loadConfig(envFrom(map[string]string{"STORAGE_ADMIN_SHUTDOWN_TIMEOUT": raw}))
		require.ErrorContains(t, err, "STORAGE_ADMIN_SHUTDOWN_TIMEOUT", raw)
	}
}

func TestLoadConfig_NotificationsAreOffByDefaultAndSendAsStorage(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Empty(t, cfg.NotificationWorkerAddr, "notifications are opt-in")
	require.Equal(t, "storage", cfg.NotificationSourceService)
}

func TestLoadConfig_NotificationsOnRequireEveryHydraVariable(t *testing.T) {
	_, err := loadConfig(envFrom(map[string]string{"STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR": "localhost:9097"}))

	require.Error(t, err)
	require.ErrorContains(t, err, "STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR")
	for _, name := range []string{"STORAGE_ADMIN_HYDRA_TOKEN_URL", "STORAGE_ADMIN_HYDRA_CLIENT_ID", "STORAGE_ADMIN_HYDRA_CLIENT_SECRET"} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadConfig_AcceptsNotificationsWithHydraVariablesAndOverrides(t *testing.T) {
	cfg, err := loadConfig(envFrom(map[string]string{
		"STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR":    "notification-worker:9097",
		"STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE": "storage-staging",
		"STORAGE_ADMIN_HYDRA_TOKEN_URL":             "http://localhost:4444/oauth2/token",
		"STORAGE_ADMIN_HYDRA_CLIENT_ID":             "storage",
		"STORAGE_ADMIN_HYDRA_CLIENT_SECRET":         "secret",
	}))

	require.NoError(t, err)
	require.Equal(t, "notification-worker:9097", cfg.NotificationWorkerAddr)
	require.Equal(t, "storage-staging", cfg.NotificationSourceService)
}

func TestLoadConfig_RejectsInvalidNotificationSourceServiceOnlyWhenNotificationsAreOn(t *testing.T) {
	env := map[string]string{"STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE": "Bad Name"}
	_, err := loadConfig(envFrom(env))
	require.NoError(t, err, "an unused notification setting must not block startup")

	env["STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR"] = "localhost:9097"
	env["STORAGE_ADMIN_HYDRA_TOKEN_URL"] = "http://h"
	env["STORAGE_ADMIN_HYDRA_CLIENT_ID"] = "id"
	env["STORAGE_ADMIN_HYDRA_CLIENT_SECRET"] = "s"
	_, err = loadConfig(envFrom(env))
	require.ErrorContains(t, err, "STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE")
}
