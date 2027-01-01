package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
	rbacv1 "k8s.io/api/rbac/v1"
)

func validConfig() Config {
	return Config{
		TraefikNamespace:         "traefik",
		StorageNamespace:         "storage",
		StoragePodLabels:         map[string]string{"app": "seaweedfs-s3"},
		StoragePort:              8333,
		GatewayPort:              443,
		GatewayURL:               "https://api.minerva.example.com",
		PodSecurityVersion:       "v1.34",
		EgressDenyCIDRs:          []string{"10.244.0.0/16", "fd00:10::/64"},
		DefaultQuota:             DefaultQuota(),
		WorkloadIdentityAudience: "minerva-platform",
		AppsBaseDomain:           "apps.example.com",
		SecretReaders: map[string]rbacv1.Subject{
			"build-controller": {Kind: "ServiceAccount", Namespace: "build", Name: "build-controller"},
			"config-admin":     {Kind: "ServiceAccount", Namespace: "config", Name: "config-admin"},
			"database-admin":   {Kind: "ServiceAccount", Namespace: "database", Name: "database-admin"},
			"kv-admin":         {Kind: "ServiceAccount", Namespace: "kv", Name: "kv-admin"},
		},
	}
}

func TestConfigValidate_acceptsCompleteConfig(t *testing.T) {
	require.NoError(t, validConfig().Validate())
}

func TestConfigValidate_rejectsMissingRequiredSettings(t *testing.T) {
	cases := map[string]func(*Config){
		"traefik namespace":              func(c *Config) { c.TraefikNamespace = "" },
		"storage namespace":              func(c *Config) { c.StorageNamespace = "" },
		"storage pod labels":             func(c *Config) { c.StoragePodLabels = nil },
		"storage port":                   func(c *Config) { c.StoragePort = 0 },
		"gateway port":                   func(c *Config) { c.GatewayPort = 0 },
		"gateway url":                    func(c *Config) { c.GatewayURL = "" },
		"gateway url without scheme":     func(c *Config) { c.GatewayURL = "api.minerva.example.com" },
		"gateway url with path":          func(c *Config) { c.GatewayURL = "https://api.minerva.example.com/v1" },
		"pod security version":           func(c *Config) { c.PodSecurityVersion = "" },
		"egress deny cidrs":              func(c *Config) { c.EgressDenyCIDRs = nil },
		"malformed cidr":                 func(c *Config) { c.EgressDenyCIDRs = []string{"not-a-cidr"} },
		"workload identity audience":     func(c *Config) { c.WorkloadIdentityAudience = "" },
		"apps base domain":               func(c *Config) { c.AppsBaseDomain = "" },
		"apps base domain with scheme":   func(c *Config) { c.AppsBaseDomain = "https://apps.example.com" },
		"apps base domain with wildcard": func(c *Config) { c.AppsBaseDomain = "*.apps.example.com" },
		"default quota":                  func(c *Config) { c.DefaultQuota.RequestsCPU = "" },
		"malformed quantity":             func(c *Config) { c.DefaultQuota.LimitsMemory = "lots" },
		"limits ephemeral storage":       func(c *Config) { c.DefaultQuota.LimitsEphemeralStorage = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := validConfig()
			mutate(&cfg)
			require.Error(t, cfg.Validate())
		})
	}
}

func TestConfigValidate_registryEgressIsAllOrNothing(t *testing.T) {
	complete := func() Config {
		c := validConfig()
		c.RegistryNamespace = "registry"
		c.RegistryPodLabels = map[string]string{"app.kubernetes.io/name": "zot"}
		c.RegistryPort = 5000
		return c
	}
	require.NoError(t, complete().Validate())

	cases := map[string]func(*Config){
		"registry namespace":  func(c *Config) { c.RegistryNamespace = "" },
		"registry pod labels": func(c *Config) { c.RegistryPodLabels = nil },
		"registry port":       func(c *Config) { c.RegistryPort = 0 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := complete()
			mutate(&c)
			require.Error(t, c.Validate())
		})
	}
}

// Each custom domain's cert-manager HTTP-01 solver takes one Service in the
// Environment Namespace while the challenge is pending (ADR-0105), beside the
// Services of the applications themselves (a canary uses three). 20 made
// concurrent issuance for 20 domains hit "exceeded quota" (spike S1/S3).
func TestDefaultQuota_ServicesCoversConcurrentCustomDomainSolvers(t *testing.T) {
	const minServices = 40

	if got := DefaultQuota().Services; got < minServices {
		t.Fatalf("DefaultQuota().Services = %d, want >= %d", got, minServices)
	}
}

func TestConfigValidate_rejectsAMalformedStorageCIDR(t *testing.T) {
	cfg := validConfig()
	cfg.StorageCIDRs = []string{"not-a-cidr"}

	require.ErrorContains(t, cfg.Validate(), "StorageCIDRs")
}

func TestConfigValidate_acceptsStorageCIDRs(t *testing.T) {
	cfg := validConfig()
	cfg.StorageCIDRs = []string{"172.18.0.5/32"}

	require.NoError(t, cfg.Validate())
}

func TestConfigValidate_rejectsAStorageAddrInsideTheDenyRangesWithoutAnIPBlock(t *testing.T) {
	// Arrange: kind's Docker network sits inside 172.16.0.0/12, a builtin deny range.
	cfg := validConfig()
	cfg.StorageAddrs = []string{"172.18.0.5"}

	// Act
	err := cfg.Validate()

	// Assert
	require.ErrorContains(t, err, "StorageAddrs")
	require.ErrorContains(t, err, "172.18.0.5")
	require.ErrorContains(t, err, "StorageCIDRs")
}

func TestConfigValidate_rejectsAStorageAddrInsideAConfiguredDenyCIDRWithoutAnIPBlock(t *testing.T) {
	cfg := validConfig() // EgressDenyCIDRs includes fd00:10::/64
	cfg.StorageAddrs = []string{"fd00:10::9"}

	require.ErrorContains(t, cfg.Validate(), "StorageAddrs")
}

func TestConfigValidate_acceptsAStorageAddrInsideTheDenyRangesWhenAnIPBlockCoversIt(t *testing.T) {
	cfg := validConfig()
	cfg.StorageAddrs = []string{"172.18.0.5"}
	cfg.StorageCIDRs = []string{"172.18.0.0/24"}

	require.NoError(t, cfg.Validate())
}

func TestConfigValidate_acceptsAPublicStorageAddrWithoutAnIPBlock(t *testing.T) {
	cfg := validConfig()
	cfg.StorageAddrs = []string{"203.0.113.10"} // the internet egress rule already reaches it

	require.NoError(t, cfg.Validate())
}

func TestConfigValidate_rejectsAMalformedStorageAddr(t *testing.T) {
	cfg := validConfig()
	cfg.StorageAddrs = []string{"s3.storage.example.com"}

	require.ErrorContains(t, cfg.Validate(), "StorageAddrs")
}

func TestConfigValidate_rejectsATenantNATSCIDRThatIsNotACIDR(t *testing.T) {
	cfg := validConfig()
	cfg.TenantNATSCIDRs = []string{"not-a-cidr"}

	require.ErrorContains(t, cfg.Validate(), "TenantNATSCIDRs")
}

func TestConfigValidate_rejectsATenantNATSAddrInsideTheDenyRangesWithoutAnIPBlock(t *testing.T) {
	// Arrange: kind's Docker network sits inside 172.16.0.0/12, a builtin deny range.
	cfg := validConfig()
	cfg.TenantNATSAddrs = []string{"172.18.0.6"}

	// Act
	err := cfg.Validate()

	// Assert
	require.ErrorContains(t, err, "TenantNATSAddrs")
	require.ErrorContains(t, err, "172.18.0.6")
	require.ErrorContains(t, err, "TenantNATSCIDRs")
}

func TestConfigValidate_acceptsATenantNATSAddrInsideTheDenyRangesWhenAnIPBlockCoversIt(t *testing.T) {
	cfg := validConfig()
	cfg.TenantNATSAddrs = []string{"172.18.0.6"}
	cfg.TenantNATSCIDRs = []string{"172.18.0.0/24"}

	require.NoError(t, cfg.Validate())
}

func TestConfigValidate_acceptsAPublicTenantNATSAddr(t *testing.T) {
	cfg := validConfig()
	cfg.TenantNATSAddrs = []string{"203.0.113.20"} // the internet egress rule already reaches it

	require.NoError(t, cfg.Validate())
}

func TestConfigValidate_rejectsATenantNATSAddrThatIsNotAnIP(t *testing.T) {
	cfg := validConfig()
	cfg.TenantNATSAddrs = []string{"nats.example.com"}

	require.ErrorContains(t, cfg.Validate(), "TenantNATSAddrs")
}

func TestConfigValidate_aStorageCIDRDoesNotCoverATenantNATSAddr(t *testing.T) {
	cfg := validConfig()
	cfg.StorageCIDRs = []string{"172.18.0.0/24"}
	cfg.TenantNATSAddrs = []string{"172.18.0.6"}

	require.ErrorContains(t, cfg.Validate(), "TenantNATSCIDRs")
}
