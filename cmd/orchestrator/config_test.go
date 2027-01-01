package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func completeEnv() map[string]string {
	return map[string]string{
		"PLATFORM_TRAEFIK_NAMESPACE":          "traefik",
		"PLATFORM_EGRESS_DENY_CIDRS":          "10.244.0.0/16, 10.96.0.0/12",
		"PLATFORM_STORAGE_NAMESPACE":          "storage",
		"PLATFORM_STORAGE_POD_LABELS":         "app=seaweedfs-s3,component=s3",
		"PLATFORM_STORAGE_PORT":               "8333",
		"PLATFORM_GATEWAY_PORT":               "443",
		"PLATFORM_GATEWAY_URL":                "https://api.minerva.example.com",
		"PLATFORM_POD_SECURITY_VERSION":       "v1.34",
		"PLATFORM_WORKLOAD_IDENTITY_AUDIENCE": "minerva-platform",
		"PLATFORM_APPS_BASE_DOMAIN":           "apps.example.com",
		"PLATFORM_ENV_SECRET_READERS": `{"build-controller":{"kind":"ServiceAccount","namespace":"build","name":"build-controller"},` +
			`"config-admin":{"kind":"User","name":"platform:system:serviceaccount:config:config-admin"},` +
			`"database-admin":{"kind":"ServiceAccount","namespace":"database","name":"database-admin"},` +
			`"kv-admin":{"kind":"ServiceAccount","namespace":"kv","name":"kv-admin"}}`,
	}
}

func TestLoadOrchestratorConfig_parsesCompleteEnvironment(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))

	require.NoError(t, err)
	require.Equal(t, "traefik", cfg.TraefikNamespace)
	require.Equal(t, []string{"10.244.0.0/16", "10.96.0.0/12"}, cfg.EgressDenyCIDRs)
	require.Equal(t, map[string]string{"app": "seaweedfs-s3", "component": "s3"}, cfg.StoragePodLabels)
	require.Equal(t, int32(8333), cfg.StoragePort)
	require.Equal(t, int32(443), cfg.GatewayPort)
	require.Equal(t, "https://api.minerva.example.com", cfg.GatewayURL)
	require.Equal(t, "minerva-platform", cfg.WorkloadIdentityAudience)
	require.Equal(t, "apps.example.com", cfg.AppsBaseDomain)
	require.Equal(t, "ServiceAccount", cfg.SecretReaders["build-controller"].Kind)
	require.Equal(t, "platform:system:serviceaccount:config:config-admin", cfg.SecretReaders["config-admin"].Name)
}

func TestLoadOrchestratorConfig_readsTheEgressPortLimits(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_EGRESS_PORT_LIMITS"] = `[{"cidr":"203.0.113.10/32","ports":[443,4222]}]`

	cfg, err := loadOrchestratorConfig(envFrom(env))

	require.NoError(t, err)
	require.Len(t, cfg.EgressPortLimits, 1)
	require.Equal(t, "203.0.113.10/32", cfg.EgressPortLimits[0].CIDR)
	require.Equal(t, []int32{443, 4222}, cfg.EgressPortLimits[0].Ports)
}

// A misspelled field would silently leave the platform's address open, so it is refused.
func TestLoadOrchestratorConfig_rejectsMalformedEgressPortLimits(t *testing.T) {
	for _, raw := range []string{`[{"cidr":`, `[{"cidr":"203.0.113.10/32","port":[443]}]`, `[] []`} {
		env := completeEnv()
		env["PLATFORM_EGRESS_PORT_LIMITS"] = raw

		_, err := loadOrchestratorConfig(envFrom(env))

		require.ErrorContains(t, err, "PLATFORM_EGRESS_PORT_LIMITS", raw)
	}
}

func TestLoadOrchestratorConfig_rejectsMalformedSecretReaders(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_ENV_SECRET_READERS"] = `{"build-controller":`

	_, err := loadOrchestratorConfig(envFrom(env))

	require.Error(t, err)
}

func TestLoadOrchestratorConfig_failsFastOnMissingOrMalformedSettings(t *testing.T) {
	for _, key := range []string{
		"PLATFORM_TRAEFIK_NAMESPACE", "PLATFORM_EGRESS_DENY_CIDRS", "PLATFORM_STORAGE_NAMESPACE",
		"PLATFORM_STORAGE_POD_LABELS", "PLATFORM_STORAGE_PORT", "PLATFORM_GATEWAY_PORT", "PLATFORM_GATEWAY_URL", "PLATFORM_POD_SECURITY_VERSION", "PLATFORM_WORKLOAD_IDENTITY_AUDIENCE", "PLATFORM_APPS_BASE_DOMAIN", "PLATFORM_ENV_SECRET_READERS",
	} {
		t.Run("missing "+key, func(t *testing.T) {
			env := completeEnv()
			delete(env, key)
			_, err := loadOrchestratorConfig(envFrom(env))
			require.Error(t, err)
		})
	}

	env := completeEnv()
	env["PLATFORM_STORAGE_POD_LABELS"] = "no-equals-sign"
	_, err := loadOrchestratorConfig(envFrom(env))
	require.Error(t, err)

	env = completeEnv()
	env["PLATFORM_STORAGE_PORT"] = "eighty"
	_, err = loadOrchestratorConfig(envFrom(env))
	require.Error(t, err)
}

func TestLoadOrchestratorConfig_flaggerIsOptionalAndOffByDefault(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))
	require.NoError(t, err)
	require.False(t, cfg.FlaggerEnabled)

	env := completeEnv()
	env["PLATFORM_FLAGGER_ENABLED"] = "true"
	cfg, err = loadOrchestratorConfig(envFrom(env))
	require.NoError(t, err)
	require.True(t, cfg.FlaggerEnabled)
}

func TestLoadOrchestratorConfig_rejectsAnUnparsableFlaggerFlag(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_FLAGGER_ENABLED"] = "maybe"

	_, err := loadOrchestratorConfig(envFrom(env))

	require.ErrorContains(t, err, "PLATFORM_FLAGGER_ENABLED")
}

func TestLoadOrchestratorConfig_knativeIsOptionalAndOffByDefault(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))
	require.NoError(t, err)
	require.False(t, cfg.KnativeEnabled)

	env := completeEnv()
	env["PLATFORM_KNATIVE_ENABLED"] = "true"
	cfg, err = loadOrchestratorConfig(envFrom(env))
	require.NoError(t, err)
	require.True(t, cfg.KnativeEnabled)
}

func TestLoadOrchestratorConfig_readsTheWorkloadAuthAddress(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_WORKLOAD_AUTH_ADDRESS"] = "http://workload-auth.minerva.svc/verify"

	cfg, err := loadOrchestratorConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, "http://workload-auth.minerva.svc/verify", cfg.WorkloadAuthAddress)
}

func TestLoadOrchestratorConfig_rejectsAnUnparsableKnativeFlag(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_KNATIVE_ENABLED"] = "maybe"

	_, err := loadOrchestratorConfig(envFrom(env))

	require.ErrorContains(t, err, "PLATFORM_KNATIVE_ENABLED")
}

func TestLoadOrchestratorConfig_readsThePrometheusNamespace(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))
	require.NoError(t, err)
	require.Empty(t, cfg.PrometheusNamespace)

	env := completeEnv()
	env["PLATFORM_PROMETHEUS_NAMESPACE"] = "monitoring"
	cfg, err = loadOrchestratorConfig(envFrom(env))
	require.NoError(t, err)
	require.Equal(t, "monitoring", cfg.PrometheusNamespace)
}

func TestLoadNotificationConfig_isOffWithoutAWorkerAddress(t *testing.T) {
	cfg, err := loadNotificationConfig(envFrom(map[string]string{}))

	require.NoError(t, err)
	require.Empty(t, cfg.WorkerAddr)
	require.Equal(t, "orchestrator", cfg.SourceService)
}

func TestLoadNotificationConfig_requiresEveryHydraVariableWhenOn(t *testing.T) {
	_, err := loadNotificationConfig(envFrom(map[string]string{"ORCHESTRATOR_NOTIFICATION_WORKER_ADDR": "localhost:9097"}))

	require.Error(t, err)
	for _, name := range []string{"ORCHESTRATOR_HYDRA_TOKEN_URL", "ORCHESTRATOR_HYDRA_CLIENT_ID", "ORCHESTRATOR_HYDRA_CLIENT_SECRET"} {
		require.ErrorContains(t, err, name)
	}
}

func TestLoadNotificationConfig_acceptsACompleteConfigurationAndChecksTheSourceName(t *testing.T) {
	env := map[string]string{
		"ORCHESTRATOR_NOTIFICATION_WORKER_ADDR": "localhost:9097",
		"ORCHESTRATOR_HYDRA_TOKEN_URL":          "http://localhost:4444/oauth2/token",
		"ORCHESTRATOR_HYDRA_CLIENT_ID":          "orchestrator",
		"ORCHESTRATOR_HYDRA_CLIENT_SECRET":      "secret",
	}
	cfg, err := loadNotificationConfig(envFrom(env))
	require.NoError(t, err)
	require.Equal(t, "localhost:9097", cfg.WorkerAddr)
	require.Equal(t, "orchestrator", cfg.ClientID)

	env["ORCHESTRATOR_NOTIFICATION_SOURCE_SERVICE"] = "Bad Name"
	_, err = loadNotificationConfig(envFrom(env))
	require.ErrorContains(t, err, "ORCHESTRATOR_NOTIFICATION_SOURCE_SERVICE")
}

func TestLoadOrchestratorConfig_releaseRetentionIsOptionalAndParsed(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))
	require.NoError(t, err)
	require.Zero(t, cfg.ReleaseRetentionCount)

	env := completeEnv()
	env["RELEASE_RETENTION_COUNT"] = "25"
	cfg, err = loadOrchestratorConfig(envFrom(env))
	require.NoError(t, err)
	require.Equal(t, 25, cfg.ReleaseRetentionCount)
}

func TestLoadOrchestratorConfig_rejectsANonPositiveOrUnparsableReleaseRetention(t *testing.T) {
	for _, bad := range []string{"0", "-3", "many"} {
		env := completeEnv()
		env["RELEASE_RETENTION_COUNT"] = bad

		_, err := loadOrchestratorConfig(envFrom(env))

		require.ErrorContains(t, err, "RELEASE_RETENTION_COUNT", bad)
	}
}

func TestLoadOrchestratorConfig_parsesOptionalInClusterRegistry(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_REGISTRY_NAMESPACE"] = "registry"
	env["PLATFORM_REGISTRY_POD_LABELS"] = "app.kubernetes.io/name=zot"
	env["PLATFORM_REGISTRY_PORT"] = "5000"

	cfg, err := loadOrchestratorConfig(envFrom(env))

	require.NoError(t, err)
	require.Equal(t, "registry", cfg.RegistryNamespace)
	require.Equal(t, map[string]string{"app.kubernetes.io/name": "zot"}, cfg.RegistryPodLabels)
	require.Equal(t, int32(5000), cfg.RegistryPort)
}

func TestLoadOrchestratorConfig_registryIsOffWhenUnset(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))

	require.NoError(t, err)
	require.Empty(t, cfg.RegistryNamespace)
	require.Zero(t, cfg.RegistryPort)
}

func TestLoadOrchestratorConfig_rejectsPartialRegistrySettings(t *testing.T) {
	env := completeEnv()
	env["PLATFORM_REGISTRY_NAMESPACE"] = "registry"

	_, err := loadOrchestratorConfig(envFrom(env))

	require.Error(t, err)
}

func TestLoadOrchestratorConfig_canaryStallTimeoutIsOptionalAndValidated(t *testing.T) {
	cfg, err := loadOrchestratorConfig(envFrom(completeEnv()))
	require.NoError(t, err)
	require.Zero(t, cfg.CanaryStallTimeout)

	env := completeEnv()
	env["CANARY_STALL_TIMEOUT"] = "45m"
	cfg, err = loadOrchestratorConfig(envFrom(env))
	require.NoError(t, err)
	require.Equal(t, 45*time.Minute, cfg.CanaryStallTimeout)

	env["CANARY_STALL_TIMEOUT"] = "soon"
	_, err = loadOrchestratorConfig(envFrom(env))
	require.ErrorContains(t, err, "CANARY_STALL_TIMEOUT")
}
