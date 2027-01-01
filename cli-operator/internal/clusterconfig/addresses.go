package clusterconfig

import (
	"errors"
	"fmt"
	"net/netip"

	"gopkg.in/yaml.v3"
)

// noPublicAddresses says in a file that there is no public address.
const noPublicAddresses = "none"

// PublicAddresses are the public IP addresses of a cluster's nodes, those that
// tenant Pods could send to and that its traffic leaves with. Tenants reach
// only the public ports on them (SEC-018), so none may be missing, and no
// automatic source knows them all behind a NAT: the operator lists them, or
// writes "none". The zero value says neither and is invalid.
type PublicAddresses struct {
	None bool
	List []string
}

// UnmarshalYAML reads a list of addresses or the word "none".
func (a *PublicAddresses) UnmarshalYAML(node *yaml.Node) error {
	switch {
	case node.Kind == yaml.SequenceNode:
		var list []string
		if err := node.Decode(&list); err != nil {
			return err
		}
		*a = PublicAddresses{List: list}
		return nil
	case node.Kind == yaml.ScalarNode && node.Value == noPublicAddresses:
		*a = PublicAddresses{None: true}
		return nil
	default:
		return fmt.Errorf("line %d: public addresses must be a list of IP addresses, or %s", node.Line, noPublicAddresses)
	}
}

// MarshalYAML writes what UnmarshalYAML reads.
func (a PublicAddresses) MarshalYAML() (any, error) {
	if a.None {
		return noPublicAddresses, nil
	}
	return a.List, nil
}

// sharedAddressSpace is carrier-grade NAT (RFC 6598), which netip does not
// count as private.
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

// Validate checks that the addresses are stated, and that each is public. The
// orchestrator denies the private ranges and refuses a port limit inside one,
// since allowing ports there would open it.
func (a PublicAddresses) Validate() error {
	if a.None && len(a.List) == 0 {
		return nil
	}
	if a.None || len(a.List) == 0 {
		return fmt.Errorf("is required: list the public IP addresses, or write %s", noPublicAddresses)
	}
	var problems []error
	for _, raw := range a.List {
		address, err := netip.ParseAddr(raw)
		switch {
		case err != nil || address.Zone() != "" || address.Is4In6():
			problems = append(problems, fmt.Errorf("%q must be one IPv4 or IPv6 address, written as such", raw))
		case !address.IsGlobalUnicast() || address.IsPrivate() || sharedAddressSpace.Contains(address):
			problems = append(problems, fmt.Errorf("%q is not a public address", raw))
		}
	}
	return errors.Join(problems...)
}
