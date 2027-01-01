package orchestrator

import (
	"errors"
	"fmt"
	"net/netip"

	networkingv1 "k8s.io/api/networking/v1"
)

const egressPortLimitedPolicy = "allow-egress-port-limited"

// EgressPortLimit is an address range tenant egress reaches on the listed TCP ports only
// (ADR-0081, SEC-018): a public address that serves tenants and also holds ports they must not
// reach, such as a node that runs both the public gateway and a kube-apiserver.
type EgressPortLimit struct {
	CIDR  string  `json:"cidr"`
	Ports []int32 `json:"ports"`
}

// validateEgressPortLimits keeps the limits narrowing only. NetworkPolicy allow rules add up, so
// a limit inside a denied range would open it, and two limits on the same addresses would admit
// the ports of both.
func validateEgressPortLimits(limits []EgressPortLimit, denied []string) error {
	var taken []netip.Prefix
	for _, cidr := range append(append([]string{}, builtinDenyCIDRs...), denied...) {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return fmt.Errorf("deny range %q: %w", cidr, err)
		}
		taken = append(taken, prefix)
	}
	for _, limit := range limits {
		prefix, err := parseLimitCIDR(limit)
		if err != nil {
			return fmt.Errorf("%q: %w", limit.CIDR, err)
		}
		for _, other := range taken {
			if prefix.Overlaps(other) {
				return fmt.Errorf("%q overlaps %s, a deny range or another limit", limit.CIDR, other)
			}
		}
		taken = append(taken, prefix)
	}
	return nil
}

func parseLimitCIDR(limit EgressPortLimit) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(limit.CIDR)
	if err != nil {
		return netip.Prefix{}, err
	}
	if prefix != prefix.Masked() || prefix.Addr().Is4In6() {
		return netip.Prefix{}, errors.New("must be a network address, IPv4 or IPv6 written as such")
	}
	if len(limit.Ports) == 0 {
		return netip.Prefix{}, errors.New("needs at least one port")
	}
	for _, port := range limit.Ports {
		if port < 1 || port > 65535 {
			return netip.Prefix{}, fmt.Errorf("port %d is out of range", port)
		}
	}
	return prefix, nil
}

// buildEgressPortLimitedPolicy allows every Pod, Build Pods included, the listed ports of the
// limited ranges, which the internet rule excludes. It is generated without rules when there are
// no limits, which admits nothing: the reconciler deletes no policy, so this overwrites old rules.
func buildEgressPortLimitedPolicy(ns string, limits []EgressPortLimit) *networkingv1.NetworkPolicy {
	policy := newPolicy(ns, egressPortLimitedPolicy, networkingv1.PolicyTypeEgress)
	for _, limit := range limits {
		rule := networkingv1.NetworkPolicyEgressRule{
			To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: limit.CIDR}}},
		}
		for _, port := range limit.Ports {
			rule.Ports = append(rule.Ports, tcpPort(port))
		}
		policy.Spec.Egress = append(policy.Spec.Egress, rule)
	}
	return policy
}

// egressExcluded is what the internet rule leaves out beyond the built-in ranges.
func egressExcluded(cfg Config) []string {
	excluded := append([]string{}, cfg.EgressDenyCIDRs...)
	for _, limit := range cfg.EgressPortLimits {
		excluded = append(excluded, limit.CIDR)
	}
	return excluded
}
