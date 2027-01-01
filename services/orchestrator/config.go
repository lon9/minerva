// Package orchestrator implements the controller-runtime reconcilers that turn
// paas.dev CRDs into Kubernetes workloads (docs/design/application-execution-design.md, ch.5).
package orchestrator

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

// QuotaDefaults are the platform-default ResourceQuota values (ADR-0081 4.).
// Environment.spec.quota overrides individual fields.
type QuotaDefaults struct {
	RequestsCPU              string
	RequestsMemory           string
	LimitsCPU                string
	LimitsMemory             string
	RequestsEphemeralStorage string
	LimitsEphemeralStorage   string
	Pods                     int32
	Services                 int32
	Secrets                  int32
	ConfigMaps               int32
}

// DefaultQuota returns ADR-0081's starting-point values.
func DefaultQuota() QuotaDefaults {
	return QuotaDefaults{
		RequestsCPU:              "4",
		RequestsMemory:           "8Gi",
		LimitsCPU:                "8",
		LimitsMemory:             "16Gi",
		RequestsEphemeralStorage: "20Gi",
		LimitsEphemeralStorage:   "40Gi",
		Pods:                     50,
		Services:                 40, // 20 in ADR-0081; doubled for concurrent custom domain solvers (ADR-0105)
		Secrets:                  100,
		ConfigMaps:               50,
	}
}

// Config is the platform wiring the Orchestrator needs. Every field is
// required: a wrong value silently blocks or over-opens tenant traffic
// (ADR-0081 Risks), so startup fails instead of guessing defaults.
type Config struct {
	// TraefikNamespace is PLATFORM_TRAEFIK_NAMESPACE.
	TraefikNamespace string
	// EgressDenyCIDRs is PLATFORM_EGRESS_DENY_CIDRS (Pod/Service/node ranges).
	EgressDenyCIDRs []string
	// EgressPortLimits is PLATFORM_EGRESS_PORT_LIMITS: public addresses tenants reach on the
	// listed ports only. Optional.
	EgressPortLimits []EgressPortLimit
	// StorageNamespace/StoragePodLabels/StoragePort locate the SeaweedFS S3 endpoint (ADR-0066).
	StorageNamespace string
	StoragePodLabels map[string]string
	StoragePort      int32
	// StorageCIDRs is PLATFORM_STORAGE_CIDRS: addresses of a Storage cluster that runs apart from
	// this one (storage-cluster-separation). Each becomes an ipBlock on allow-egress-storage, which
	// is needed only when the address lies inside EgressDenyCIDRs; outside them the internet egress
	// rule already reaches it. Optional.
	StorageCIDRs []string
	// StorageAddrs is PLATFORM_STORAGE_ADDRS: the IP addresses tenants reach the separate Storage
	// cluster at (its ingress). Used only to validate: an address inside the deny ranges that no
	// StorageCIDRs entry covers would silently cut tenants off from S3, so startup fails instead.
	// IP literals only (no DNS lookup at startup). Optional.
	StorageAddrs []string
	// TenantNATSCIDRs is PLATFORM_TENANT_NATS_CIDRS: addresses of a tenant NATS cluster that runs
	// apart from this one (its load balancer). Each gets an ipBlock on every Environment's
	// allow-egress-tenant-nats (NATS client port only). Needed only when an address lies inside
	// EgressDenyCIDRs; outside them the internet egress rule already reaches it. Optional.
	TenantNATSCIDRs []string
	// TenantNATSAddrs is PLATFORM_TENANT_NATS_ADDRS: the IP addresses tenants reach that cluster at.
	// Used only to validate, like StorageAddrs: an address inside the deny ranges that no
	// TenantNATSCIDRs entry covers would silently cut tenants off from PubSub. IP literals only.
	// Optional.
	TenantNATSAddrs []string
	// RegistryNamespace/RegistryPodLabels/RegistryPort locate an in-cluster image
	// registry (PLATFORM_REGISTRY_*) so Build Pods can push to it: the internet
	// egress rule excludes the Pod/Service ranges it lives in. All three or none;
	// unset when the registry is reached over the internet. Optional.
	RegistryNamespace string
	RegistryPodLabels map[string]string
	RegistryPort      int32
	// GatewayPort is the Traefik public entryPoint port tenants call Minerva through.
	GatewayPort int32
	// GatewayURL is PLATFORM_GATEWAY_URL: the gateway origin (scheme and host, no
	// path) a workload calls the Minerva API through. It is injected into every
	// Application and Function as MINERVA_API_URL.
	GatewayURL string
	// PodSecurityVersion pins the pod-security.kubernetes.io/*-version labels (e.g. "v1.34").
	PodSecurityVersion string
	DefaultQuota       QuotaDefaults
	// WorkloadIdentityAudience is PLATFORM_WORKLOAD_IDENTITY_AUDIENCE: the single
	// `aud` of the projected ServiceAccount token every Application Pod gets,
	// which IAM verifies on exchange (ADR-0063 Decision 2).
	WorkloadIdentityAudience string
	// FlaggerEnabled is PLATFORM_FLAGGER_ENABLED. It is off in clusters without
	// Flagger's CRD, where Canary Releases are refused rather than the whole
	// Orchestrator failing to start (ADR-0071). Optional, unlike the rest.
	FlaggerEnabled bool
	// KnativeEnabled is PLATFORM_KNATIVE_ENABLED. It is off in clusters without
	// Knative Serving's CRDs, where the FunctionReconciler is not registered so
	// the Orchestrator still starts; Function.status then reads KnativeUnavailable
	// from the function-admin side (ADR-0108). Optional, like FlaggerEnabled.
	KnativeEnabled bool
	// WorkspacesEnabled is PLATFORM_WORKSPACES_ENABLED (ADR-0161): every Environment gets the
	// workspace deny and allow policies, and Workspaces are run. It needs Cilium, whose deny rules
	// are what closes a workspace. Optional.
	WorkspacesEnabled bool
	// PrometheusNamespace is PLATFORM_PROMETHEUS_NAMESPACE: where the Prometheus
	// that scrapes Function queue-proxy metrics (port 9091) and Database exporter
	// metrics (port 9187) runs. When set with KnativeEnabled, each env Namespace
	// allows ingress from it to Function Pods on 9091 only; each Database's
	// NetworkPolicy allows it on 9187 only. Without it the default-deny leaves
	// every scrape target down. Optional.
	PrometheusNamespace string
	// WorkloadAuthAddress is PLATFORM_WORKLOAD_AUTH_ADDRESS: the base URL of
	// workload-auth (ADR-0111, ADR-0122); the reconciler appends
	// /function/projects/<project-id> or /application/projects/<project-id>.
	// Without it a Function or Application in IAM mode is not published at all
	// (fail closed). Optional.
	WorkloadAuthAddress string
	// FunctionInvokerImage is PLATFORM_FUNCTION_INVOKER_IMAGE: the cmd/function-invoker
	// image the schedule CronJobs run (ADR-0110). Without it a Function's schedules
	// are not created (fail closed: nothing fires). Optional.
	FunctionInvokerImage string
	// AppsBaseDomain is PLATFORM_APPS_BASE_DOMAIN: the domain under which every
	// Application's default hostname lives (ADR-0080). A bare DNS name, no
	// scheme and no wildcard; the wildcard certificate covers "*.<this>".
	AppsBaseDomain string
	// ReleaseRetentionCount is RELEASE_RETENTION_COUNT: how many of an
	// Application's newest Releases are kept besides the ones still in use
	// (ADR-0083 1.). Zero means DefaultReleaseRetentionCount. Optional.
	ReleaseRetentionCount int
	// CanaryStallTimeout is CANARY_STALL_TIMEOUT: how long a canary rollout may
	// go without moving before its Release fails. Zero means
	// DefaultCanaryStallTimeout. Optional.
	CanaryStallTimeout time.Duration

	// VolumeStorageClass is PLATFORM_VOLUME_STORAGE_CLASS: the one StorageClass the platform
	// gives Volumes (ADR-0176). Empty leaves the cluster's default class.
	VolumeStorageClass string
	// VolumeRWXStorageClass is PLATFORM_VOLUME_RWX_STORAGE_CLASS: the StorageClass for
	// ReadWriteMany Volumes. It must enforce the PVC size as a limit. Empty disables RWX: such a
	// Volume stays Pending with the reason RWXNotEnabled.
	VolumeRWXStorageClass string
	// DatabaseEnabled is PLATFORM_DATABASE_ENABLED. It is off in clusters
	// without the CloudNativePG operator and its CRDs, where the
	// DatabaseReconciler is not registered so the Orchestrator still starts
	// (ADR-0116). Optional, like KnativeEnabled; the settings below only matter
	// when it is on.
	DatabaseEnabled bool
	// KVEnabled is PLATFORM_KV_ENABLED: whether the KVStoreReconciler is registered. It needs no
	// operator, so it is only an opt-in. KVImage is PLATFORM_KV_IMAGE (empty means DefaultKVImage).
	KVEnabled bool
	KVImage   string
	// DatabaseImageRepository is PLATFORM_DATABASE_IMAGE_REPOSITORY: the
	// PostgreSQL image repository, tagged with the major version. Empty means
	// DefaultDatabaseImageRepository.
	DatabaseImageRepository string
	// DatabaseRequireAntiAffinity is PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY:
	// HA replicas must land on different nodes. Off by default because the
	// single-worker dev cluster could never place them.
	DatabaseRequireAntiAffinity bool
	// DatabaseOperatorNamespace is PLATFORM_DATABASE_OPERATOR_NAMESPACE: where
	// the CNPG operator runs, which must reach each instance manager on 8000.
	// Empty means DefaultDatabaseOperatorNamespace.
	DatabaseOperatorNamespace string
	// DatabaseBackupObjectStore is PLATFORM_DATABASE_BACKUP_OBJECT_STORE: the
	// name of the Barman Cloud ObjectStore in each Database's Namespace. Empty
	// disables WAL archiving and scheduled backups, and a Database restoring
	// from another is refused. The DatabaseReconciler creates this store in
	// each Namespace that holds a Database.
	DatabaseBackupObjectStore string
	// DatabaseBackupBucket is PLATFORM_DATABASE_BACKUP_BUCKET: the Storage
	// Service system bucket holding every backup (ADR-0092, ADR-0118). Empty
	// means DefaultDatabaseBackupBucket.
	DatabaseBackupBucket string
	// DatabaseBackupEndpointURL is PLATFORM_DATABASE_BACKUP_ENDPOINT_URL: the
	// S3 endpoint of the Storage Service. Required with DatabaseBackupObjectStore.
	DatabaseBackupEndpointURL string
	// DatabaseBackupCredentialsSecret is PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET:
	// the Secret, present in every Environment Namespace that holds a Database,
	// with ACCESS_KEY_ID, ACCESS_SECRET_KEY and ACCESS_SESSION_TOKEN. Required with
	// DatabaseBackupObjectStore. cmd/database-backup-credentials writes it.
	DatabaseBackupCredentialsSecret string

	// SecretReaders is PLATFORM_ENV_SECRET_READERS: for each service in SecretReaderServices, the
	// RBAC subject its ServiceAccount appears as in this cluster (platformIdentity of the
	// workload-rbac chart). The reconciler binds each service's read role in every Environment
	// Namespace (IMP-14). Required: without it the controllers cannot read their Secrets.
	SecretReaders map[string]rbacv1.Subject
}

// Validate reports the first missing or malformed setting.
func (c Config) Validate() error {
	switch {
	case c.TraefikNamespace == "":
		return errors.New("orchestrator config: TraefikNamespace is required")
	case c.StorageNamespace == "":
		return errors.New("orchestrator config: StorageNamespace is required")
	case len(c.StoragePodLabels) == 0:
		return errors.New("orchestrator config: StoragePodLabels is required")
	case c.StoragePort <= 0:
		return errors.New("orchestrator config: StoragePort is required")
	case !c.registryConfigConsistent():
		return errors.New("orchestrator config: RegistryNamespace, RegistryPodLabels and RegistryPort must be set together")
	case c.GatewayPort <= 0:
		return errors.New("orchestrator config: GatewayPort is required")
	case c.GatewayURL == "":
		return errors.New("orchestrator config: GatewayURL is required")
	case c.PodSecurityVersion == "":
		return errors.New("orchestrator config: PodSecurityVersion is required")
	case c.WorkloadIdentityAudience == "":
		return errors.New("orchestrator config: WorkloadIdentityAudience is required")
	case c.AppsBaseDomain == "":
		return errors.New("orchestrator config: AppsBaseDomain is required")
	case len(c.EgressDenyCIDRs) == 0:
		return errors.New("orchestrator config: EgressDenyCIDRs is required")
	case c.ReleaseRetentionCount < 0:
		return errors.New("orchestrator config: ReleaseRetentionCount must not be negative")
	case validateSecretReaders(c.SecretReaders) != nil:
		return validateSecretReaders(c.SecretReaders)
	case c.DatabaseBackupObjectStore != "" && c.DatabaseBackupEndpointURL == "":
		return errors.New("orchestrator config: DatabaseBackupEndpointURL is required with DatabaseBackupObjectStore")
	case c.DatabaseBackupObjectStore != "" && c.DatabaseBackupCredentialsSecret == "":
		return errors.New("orchestrator config: DatabaseBackupCredentialsSecret is required with DatabaseBackupObjectStore")
	}
	if errs := validation.IsDNS1123Subdomain(c.AppsBaseDomain); len(errs) > 0 {
		return fmt.Errorf("orchestrator config: AppsBaseDomain %q must be a bare DNS name: %s", c.AppsBaseDomain, errs[0])
	}
	if err := validateOrigin(c.GatewayURL); err != nil {
		return fmt.Errorf("orchestrator config: GatewayURL %q: %w", c.GatewayURL, err)
	}
	for _, cidr := range c.EgressDenyCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return fmt.Errorf("orchestrator config: EgressDenyCIDRs entry %q: %w", cidr, err)
		}
	}
	for _, cidr := range c.StorageCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return fmt.Errorf("orchestrator config: StorageCIDRs entry %q: %w", cidr, err)
		}
	}
	for _, cidr := range c.TenantNATSCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return fmt.Errorf("orchestrator config: TenantNATSCIDRs entry %q: %w", cidr, err)
		}
	}
	denied := append(append([]string{}, builtinDenyCIDRs...), egressExcluded(c)...)
	if err := validateEntranceAddrs("StorageAddrs", "StorageCIDRs", "Storage", c.StorageAddrs, c.StorageCIDRs, denied); err != nil {
		return err
	}
	if err := validateEntranceAddrs("TenantNATSAddrs", "TenantNATSCIDRs", "PubSub", c.TenantNATSAddrs, c.TenantNATSCIDRs, denied); err != nil {
		return err
	}
	if err := validateEgressPortLimits(c.EgressPortLimits, c.EgressDenyCIDRs); err != nil {
		return fmt.Errorf("orchestrator config: EgressPortLimits: %w", err)
	}
	return c.DefaultQuota.validate()
}

func (q QuotaDefaults) validate() error {
	quantities := map[string]string{
		"RequestsCPU": q.RequestsCPU, "RequestsMemory": q.RequestsMemory,
		"LimitsCPU": q.LimitsCPU, "LimitsMemory": q.LimitsMemory,
		"RequestsEphemeralStorage": q.RequestsEphemeralStorage, "LimitsEphemeralStorage": q.LimitsEphemeralStorage,
	}
	for name, v := range quantities {
		if v == "" {
			return fmt.Errorf("orchestrator config: DefaultQuota.%s is required", name)
		}
		if _, err := resource.ParseQuantity(v); err != nil {
			return fmt.Errorf("orchestrator config: DefaultQuota.%s: %w", name, err)
		}
	}
	return nil
}

func (c Config) registryEnabled() bool { return c.RegistryNamespace != "" }

func (c Config) registryConfigConsistent() bool {
	set := 0
	for _, ok := range []bool{c.RegistryNamespace != "", len(c.RegistryPodLabels) > 0, c.RegistryPort > 0} {
		if ok {
			set++
		}
	}
	return set == 0 || set == 3
}

// validateOrigin accepts only scheme://host[:port]: workloads append their own
// paths to MINERVA_API_URL, so a path, query or fragment would be silently wrong.
func validateOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http(s) origin such as https://api.example.com")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return errors.New("must not carry a path, query, fragment or credentials")
	}
	return nil
}

// validateEntranceAddrs rejects an address of a separate cluster's entrance that the internet
// egress rule cannot reach (it lies inside a deny range) and that no ipBlock entry covers.
func validateEntranceAddrs(addrField, cidrField, what string, addrs, cidrs, denied []string) error {
	deniedPrefixes := parsePrefixes(denied)
	allowedPrefixes := parsePrefixes(cidrs)
	for _, raw := range addrs {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			return fmt.Errorf("orchestrator config: %s entry %q must be an IP address: %w", addrField, raw, err)
		}
		if containsAddr(deniedPrefixes, addr) && !containsAddr(allowedPrefixes, addr) {
			return fmt.Errorf("orchestrator config: %s entry %q is inside the egress deny ranges and no %s entry covers it; tenants could not reach %s (add it to %s)", addrField, raw, cidrField, what, cidrField)
		}
	}
	return nil
}

func parsePrefixes(cidrs []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, cidr := range cidrs {
		if p, err := netip.ParsePrefix(cidr); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func containsAddr(prefixes []netip.Prefix, addr netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

func (c Config) canaryStallTimeout() time.Duration {
	if c.CanaryStallTimeout > 0 {
		return c.CanaryStallTimeout
	}
	return DefaultCanaryStallTimeout
}
