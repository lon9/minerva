package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/orchestrator"
)

// loadOrchestratorConfig builds the Orchestrator's platform wiring from
// environment variables (ADR-0081). Nothing has a default: a wrong network
// setting silently blocks or over-opens tenant traffic, so startup fails.
func loadOrchestratorConfig(getenv func(string) string) (orchestrator.Config, error) {
	storagePort, err := parsePort(getenv, "PLATFORM_STORAGE_PORT")
	if err != nil {
		return orchestrator.Config{}, err
	}
	gatewayPort, err := parsePort(getenv, "PLATFORM_GATEWAY_PORT")
	if err != nil {
		return orchestrator.Config{}, err
	}
	labels, err := parseLabels(getenv("PLATFORM_STORAGE_POD_LABELS"))
	if err != nil {
		return orchestrator.Config{}, fmt.Errorf("PLATFORM_STORAGE_POD_LABELS: %w", err)
	}
	registryLabels, registryPort, err := parseOptionalRegistry(getenv)
	if err != nil {
		return orchestrator.Config{}, err
	}
	flaggerEnabled, err := parseOptionalBool(getenv, "PLATFORM_FLAGGER_ENABLED")
	if err != nil {
		return orchestrator.Config{}, err
	}
	knativeEnabled, err := parseOptionalBool(getenv, "PLATFORM_KNATIVE_ENABLED")
	if err != nil {
		return orchestrator.Config{}, err
	}
	workspacesEnabled, err := parseOptionalBool(getenv, "PLATFORM_WORKSPACES_ENABLED")
	if err != nil {
		return orchestrator.Config{}, err
	}
	retention, err := parseOptionalPositiveInt(getenv, "RELEASE_RETENTION_COUNT")
	if err != nil {
		return orchestrator.Config{}, err
	}
	canaryStall, err := envconfig.From(getenv).PositiveDuration("CANARY_STALL_TIMEOUT", 0)
	if err != nil {
		return orchestrator.Config{}, err
	}
	databaseEnabled, err := parseOptionalBool(getenv, "PLATFORM_DATABASE_ENABLED")
	if err != nil {
		return orchestrator.Config{}, err
	}
	kvEnabled, err := parseOptionalBool(getenv, "PLATFORM_KV_ENABLED")
	if err != nil {
		return orchestrator.Config{}, err
	}
	databaseAntiAffinity, err := parseOptionalBool(getenv, "PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY")
	if err != nil {
		return orchestrator.Config{}, err
	}
	egressPortLimits, err := parseEgressPortLimits(getenv("PLATFORM_EGRESS_PORT_LIMITS"))
	if err != nil {
		return orchestrator.Config{}, err
	}
	var secretReaders map[string]rbacv1.Subject
	if raw := getenv("PLATFORM_ENV_SECRET_READERS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &secretReaders); err != nil {
			return orchestrator.Config{}, fmt.Errorf("PLATFORM_ENV_SECRET_READERS: %w", err)
		}
	}
	cfg := orchestrator.Config{
		SecretReaders:            secretReaders,
		TraefikNamespace:         getenv("PLATFORM_TRAEFIK_NAMESPACE"),
		EgressDenyCIDRs:          splitList(getenv("PLATFORM_EGRESS_DENY_CIDRS")),
		EgressPortLimits:         egressPortLimits,
		StorageNamespace:         getenv("PLATFORM_STORAGE_NAMESPACE"),
		StoragePodLabels:         labels,
		StoragePort:              storagePort,
		StorageCIDRs:             splitList(getenv("PLATFORM_STORAGE_CIDRS")),
		StorageAddrs:             splitList(getenv("PLATFORM_STORAGE_ADDRS")),
		TenantNATSCIDRs:          splitList(getenv("PLATFORM_TENANT_NATS_CIDRS")),
		TenantNATSAddrs:          splitList(getenv("PLATFORM_TENANT_NATS_ADDRS")),
		RegistryNamespace:        getenv("PLATFORM_REGISTRY_NAMESPACE"),
		RegistryPodLabels:        registryLabels,
		RegistryPort:             registryPort,
		GatewayPort:              gatewayPort,
		GatewayURL:               getenv("PLATFORM_GATEWAY_URL"),
		PodSecurityVersion:       getenv("PLATFORM_POD_SECURITY_VERSION"),
		DefaultQuota:             orchestrator.DefaultQuota(),
		WorkloadIdentityAudience: getenv("PLATFORM_WORKLOAD_IDENTITY_AUDIENCE"),
		FlaggerEnabled:           flaggerEnabled,
		KnativeEnabled:           knativeEnabled,
		WorkspacesEnabled:        workspacesEnabled,
		PrometheusNamespace:      getenv("PLATFORM_PROMETHEUS_NAMESPACE"),
		WorkloadAuthAddress:      getenv("PLATFORM_WORKLOAD_AUTH_ADDRESS"),
		FunctionInvokerImage:     getenv("PLATFORM_FUNCTION_INVOKER_IMAGE"),
		AppsBaseDomain:           getenv("PLATFORM_APPS_BASE_DOMAIN"),
		ReleaseRetentionCount:    retention,
		CanaryStallTimeout:       canaryStall,

		VolumeStorageClass:          getenv("PLATFORM_VOLUME_STORAGE_CLASS"),
		VolumeRWXStorageClass:       getenv("PLATFORM_VOLUME_RWX_STORAGE_CLASS"),
		KVEnabled:                   kvEnabled,
		KVImage:                     getenv("PLATFORM_KV_IMAGE"),
		DatabaseEnabled:             databaseEnabled,
		DatabaseImageRepository:     getenv("PLATFORM_DATABASE_IMAGE_REPOSITORY"),
		DatabaseRequireAntiAffinity: databaseAntiAffinity,
		DatabaseOperatorNamespace:   getenv("PLATFORM_DATABASE_OPERATOR_NAMESPACE"),
		DatabaseBackupObjectStore:   getenv("PLATFORM_DATABASE_BACKUP_OBJECT_STORE"),

		DatabaseBackupBucket:            getenv("PLATFORM_DATABASE_BACKUP_BUCKET"),
		DatabaseBackupEndpointURL:       getenv("PLATFORM_DATABASE_BACKUP_ENDPOINT_URL"),
		DatabaseBackupCredentialsSecret: getenv("PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET"),
	}
	if err := cfg.Validate(); err != nil {
		return orchestrator.Config{}, err
	}
	return cfg, nil
}

// parseOptionalRegistry reads the in-cluster registry's pod labels and port;
// both are zero when PLATFORM_REGISTRY_* is unset. Config.Validate rejects a
// partial set.
func parseOptionalRegistry(getenv func(string) string) (map[string]string, int32, error) {
	var labels map[string]string
	if raw := getenv("PLATFORM_REGISTRY_POD_LABELS"); raw != "" {
		parsed, err := parseLabels(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("PLATFORM_REGISTRY_POD_LABELS: %w", err)
		}
		labels = parsed
	}
	if getenv("PLATFORM_REGISTRY_PORT") == "" {
		return labels, 0, nil
	}
	port, err := parsePort(getenv, "PLATFORM_REGISTRY_PORT")
	return labels, port, err
}

func parsePort(getenv func(string) string, key string) (int32, error) {
	raw := getenv(key)
	if raw == "" {
		return 0, fmt.Errorf("%s is required", key)
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || n <= 0 || n > 65535 {
		return 0, fmt.Errorf("%s: %q is not a valid port", key, raw)
	}
	return int32(n), nil
}

// parseOptionalPositiveInt reads a positive integer that is 0 (use the
// service default) when unset.
func parseOptionalPositiveInt(getenv func(string) string, key string) (int, error) {
	raw := getenv(key)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s: %q is not a positive integer", key, raw)
	}
	return n, nil
}

// parseOptionalBool reads a boolean that defaults to false when unset.
func parseOptionalBool(getenv func(string) string, key string) (bool, error) {
	raw := getenv(key)
	if raw == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s: %q is not a boolean", key, raw)
	}
	return v, nil
}

func splitList(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// parseEgressPortLimits refuses unknown fields and trailing data: a limit that is silently
// dropped leaves its address open to every port.
func parseEgressPortLimits(raw string) ([]orchestrator.EgressPortLimit, error) {
	if raw == "" {
		return nil, nil
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var limits []orchestrator.EgressPortLimit
	if err := decoder.Decode(&limits); err != nil {
		return nil, fmt.Errorf("PLATFORM_EGRESS_PORT_LIMITS: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("PLATFORM_EGRESS_PORT_LIMITS: data after the list")
	}
	return limits, nil
}

func parseLabels(raw string) (map[string]string, error) {
	labels := map[string]string{}
	for _, pair := range splitList(raw) {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%q is not key=value", pair)
		}
		labels[k] = v
	}
	return labels, nil
}
