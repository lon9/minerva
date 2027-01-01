package clustervalues

import (
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// RecordConnection writes what the values directory holds about the cluster of
// cfg, replacing what was there, and the Platform's file if there is none yet.
// It applies nothing. It returns the files it wrote, and writes none unless
// all of it is valid and cfg agrees with the Platform's file.
//
// apiServerURL is the address the Platform uses and caData the PEM that
// verifies it. defaultRunsWorkloads may be nil once the Platform's file
// exists.
func RecordConnection(cfg clusterconfig.Config, apiServerURL, caData string, defaultRunsWorkloads *bool) ([]string, error) {
	connection := Connection{
		APIServerURL: apiServerURL, CAData: caData, PublicAddresses: cfg.PublicAddresses,
		TenantDomain: cfg.Domain, Distribution: cfg.Distribution,
	}
	platformAddresses := cfg.Platform.PublicAddresses.Validate()
	if platformAddresses != nil {
		platformAddresses = fmt.Errorf("platform.publicAddresses: %w", platformAddresses)
	}
	if err := errors.Join(clusterconfig.ValidateID(cfg.ID), connection.validate(), platformAddresses); err != nil {
		return nil, fmt.Errorf("record the connection of %q: %w", cfg.ID, err)
	}

	var written []string
	platform, err := loadPlatform(cfg.ValuesDir)
	switch {
	case errors.Is(err, errMissing) && defaultRunsWorkloads == nil:
		return nil, fmt.Errorf("%s is missing, and its defaultRunsWorkloads is not known: say whether the Platform's own cluster "+
			"also runs workloads (--default-runs-workloads=true or false)", platformPath(cfg.ValuesDir))
	case errors.Is(err, errMissing):
		platform = PlatformConnection{
			Domain: cfg.Platform.Domain, PublicAddresses: cfg.Platform.PublicAddresses,
			DefaultRunsWorkloads: defaultRunsWorkloads, Storage: dataCluster(cfg.Platform.Storage), NATS: dataCluster(cfg.Platform.NATS),
		}
		if err := WritePlatformConnection(cfg.ValuesDir, platform); err != nil {
			return nil, err
		}
		written = append(written, platformPath(cfg.ValuesDir))
	case err != nil:
		return nil, err
	default:
		if err := platform.matches(cfg.Platform, defaultRunsWorkloads); err != nil {
			return nil, fmt.Errorf("%s differs from what this run was given; nothing was written. "+
				"If the Platform changed, edit that file and run again, else fix the cluster config file:\n%w",
				platformPath(cfg.ValuesDir), err)
		}
	}

	if err := writeConnection(cfg.ValuesDir, cfg.ID, connection); err != nil {
		return written, err
	}
	return append(written, filepath.Join(cfg.ValuesDir, cfg.ID, connectionFile)), nil
}

// matches says how a cluster config file, and the answer about "default" if
// one was given, differ from the Platform's file.
func (p PlatformConnection) matches(cfg clusterconfig.Platform, defaultRunsWorkloads *bool) error {
	var problems []error
	if p.Domain != cfg.Domain {
		problems = append(problems, fmt.Errorf("domain: the file says %s, platform.domain is %s", p.Domain, cfg.Domain))
	}
	problems = append(problems, sameDataCluster("storage", p.Storage, cfg.Storage),
		sameDataCluster("nats", p.NATS, cfg.NATS))
	if !samePublicAddresses(p.PublicAddresses, cfg.PublicAddresses) {
		problems = append(problems, fmt.Errorf("publicAddresses: the file says %s, platform.publicAddresses is %s",
			describeAddresses(p.PublicAddresses), describeAddresses(cfg.PublicAddresses)))
	}
	if defaultRunsWorkloads != nil && *defaultRunsWorkloads != *p.DefaultRunsWorkloads {
		problems = append(problems, fmt.Errorf("defaultRunsWorkloads: the file says %t, this run says %t",
			*p.DefaultRunsWorkloads, *defaultRunsWorkloads))
	}
	return errors.Join(problems...)
}

// sameDataCluster says how the config file's dedicated cluster differs.
func sameDataCluster(name string, recorded *DataCluster, cfg *clusterconfig.DataCluster) error {
	describe := func(d *DataCluster) string {
		if d == nil {
			return "not set"
		}
		return describeAddresses(d.PublicAddresses)
	}
	given := dataCluster(cfg)
	if (recorded == nil) == (given == nil) &&
		(recorded == nil || samePublicAddresses(recorded.PublicAddresses, given.PublicAddresses)) {
		return nil
	}
	return fmt.Errorf("%s: the file says %s, platform.%s is %s", name, describe(recorded), name, describe(given))
}

// samePublicAddresses compares the addresses, not their order or spelling.
// Both have been validated.
func samePublicAddresses(a, b clusterconfig.PublicAddresses) bool {
	set := func(addresses clusterconfig.PublicAddresses) []netip.Addr {
		out := make([]netip.Addr, 0, len(addresses.List))
		for _, raw := range addresses.List {
			out = append(out, netip.MustParseAddr(raw))
		}
		slices.SortFunc(out, netip.Addr.Compare)
		return slices.Compact(out)
	}
	return slices.Equal(set(a), set(b))
}

func describeAddresses(a clusterconfig.PublicAddresses) string {
	if a.None {
		return "none"
	}
	return "[" + strings.Join(a.List, ", ") + "]"
}
