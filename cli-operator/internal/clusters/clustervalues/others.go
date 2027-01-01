package clustervalues

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// What a join needs of the clusters joined before, whose generated values it
// renders again from the values directory.

const orchestratorRelease = "orchestrator"

// Input is what the values of the cluster are rendered from. EgressPortLimits
// is left to the caller.
func (c Connection) Input(id, arch string, platform PlatformConnection) Input {
	return Input{ID: id, Arch: arch, Distribution: c.Distribution, TenantDomain: c.TenantDomain,
		PlatformDomain: platform.Domain, SeparateStorage: platform.Storage != nil}
}

// DiffersFrom says where the cluster's config file differs from its
// connection file in what its values are rendered from.
func (c Connection) DiffersFrom(cfg clusterconfig.Connected) error {
	var problems []error
	if cfg.Domain != c.TenantDomain {
		problems = append(problems, fmt.Errorf("domain: the config file has %s, the connection file's tenantDomain is %s",
			cfg.Domain, c.TenantDomain))
	}
	if cfg.Distribution != c.Distribution {
		problems = append(problems, fmt.Errorf("distribution: the config file has %s, the connection file %s",
			cfg.Distribution, c.Distribution))
	}
	if !samePublicAddresses(c.PublicAddresses, cfg.PublicAddresses) {
		problems = append(problems, fmt.Errorf("publicAddresses: the config file has %s, the connection file %s",
			describeAddresses(cfg.PublicAddresses), describeAddresses(c.PublicAddresses)))
	}
	return errors.Join(problems...)
}

// EgressLimitConflicts names the settings of a cluster's layers above the
// generated one that would override its egress limits: with them the cluster
// would keep older limits.
func EgressLimitConflicts(valuesDir, dir string) error {
	var problems []error
	for _, layer := range []string{"values", "bootstrap"} {
		path := filepath.Join(valuesDir, dir, layer, orchestratorRelease+".yaml")
		values, err := readValues(path)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if sets(values, []string{"config", "egressPortLimits"}) {
			problems = append(problems, fmt.Errorf("%s: config.egressPortLimits overrides what join generates; remove it", path))
		}
	}
	return errors.Join(problems...)
}
