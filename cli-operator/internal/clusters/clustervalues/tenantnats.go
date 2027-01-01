package clustervalues

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"path/filepath"
	"slices"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
)

// A dedicated Tenant NATS cluster admits the nodes of the Platform and of every
// workload cluster to its client port (ADR-0150). join owns that list, in a
// chart key of its own beside the operator's networkPolicy.clientFrom.

const (
	// NATSDir is the NATS cluster's directory of the values directory.
	NATSDir = "nats"
	// NATSRelease is the release that holds the NetworkPolicy.
	NATSRelease = "nats-tenant"
)

// TenantNATSValues are what join generates of nats-tenant: the CIDR of every
// node address, the Platform's first and then each cluster's.
func (inv Inventory) TenantNATSValues() ([]byte, error) {
	cidrs := []string{}
	add := func(addresses clusterconfig.PublicAddresses) {
		for _, raw := range addresses.List {
			// LoadInventory has validated every address.
			address := netip.MustParseAddr(raw)
			cidr := netip.PrefixFrom(address, address.BitLen()).String()
			if !slices.Contains(cidrs, cidr) {
				cidrs = append(cidrs, cidr)
			}
		}
	}
	add(inv.Platform.PublicAddresses)
	for _, id := range slices.Sorted(maps.Keys(inv.Clusters)) {
		add(inv.Clusters[id].PublicAddresses)
	}
	doc, err := encode(platformHeader, object{"networkPolicy": object{"clusterClientCIDRs": cidrs}})
	if err != nil {
		return nil, fmt.Errorf("render the values of %s: %w", NATSRelease, err)
	}
	return doc, nil
}

// WriteNATSGenerated replaces the NATS cluster's generated layer.
func WriteNATSGenerated(valuesDir string, values []byte) error {
	return writeLayer(GeneratedDir(valuesDir, NATSDir), map[string][]byte{NATSRelease: values})
}

// NATSLayerConflicts names the NATS cluster's layers that would override the
// generated addresses.
func NATSLayerConflicts(valuesDir string) error {
	var problems []error
	for _, layer := range []string{"values", "bootstrap"} {
		path := filepath.Join(valuesDir, NATSDir, layer, NATSRelease+".yaml")
		values, err := readValues(path)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if sets(values, []string{"networkPolicy", "clusterClientCIDRs"}) {
			problems = append(problems, fmt.Errorf("%s: networkPolicy.clusterClientCIDRs overrides what join generates; remove it", path))
		}
	}
	return errors.Join(problems...)
}
