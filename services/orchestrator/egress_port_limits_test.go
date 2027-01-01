package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// SEC-018: a public address of the platform (its kube-apiserver and workload entryPoint share it
// with the public gateway) is limited to the ports tenants need.

func limitedConfig() Config {
	cfg := validConfig()
	cfg.EgressPortLimits = []EgressPortLimit{
		{CIDR: "203.0.113.10/32", Ports: []int32{443, 4222}},
		{CIDR: "2001:db8::1/128", Ports: []int32{443}},
	}
	return cfg
}

func exceptsByCIDR(p *networkingv1.NetworkPolicy) map[string][]string {
	out := map[string][]string{}
	for _, rule := range p.Spec.Egress {
		out[rule.To[0].IPBlock.CIDR] = rule.To[0].IPBlock.Except
	}
	return out
}

func TestEgressPortLimits_areCutOutOfTheInternetRule(t *testing.T) {
	// Act
	excepts := exceptsByCIDR(policyByName(t, buildNetworkPolicies("env-e1", limitedConfig()), "allow-egress-internet"))

	// Assert
	require.Contains(t, excepts["0.0.0.0/0"], "203.0.113.10/32")
	require.Contains(t, excepts["::/0"], "2001:db8::1/128")
	require.NotContains(t, excepts["0.0.0.0/0"], "2001:db8::1/128")
}

func TestEgressPortLimits_allowOnlyTheListedTCPPortsToEveryPod(t *testing.T) {
	// Act
	p := policyByName(t, buildNetworkPolicies("env-e1", limitedConfig()), "allow-egress-port-limited")

	// Assert: Build Pods push to the registry on this address, so only workspaces are left out.
	require.Empty(t, p.Spec.PodSelector.MatchLabels)
	require.Equal(t, []metav1.LabelSelectorRequirement{notWorkspace()}, p.Spec.PodSelector.MatchExpressions)
	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, p.Spec.PolicyTypes)
	got := map[string][]int32{}
	for _, rule := range p.Spec.Egress {
		require.Len(t, rule.To, 1)
		require.NotEmpty(t, rule.Ports, "a rule without ports would admit every port")
		for _, port := range rule.Ports {
			require.Equal(t, "TCP", string(*port.Protocol))
			got[rule.To[0].IPBlock.CIDR] = append(got[rule.To[0].IPBlock.CIDR], port.Port.IntVal)
		}
	}
	require.Equal(t, map[string][]int32{"203.0.113.10/32": {443, 4222}, "2001:db8::1/128": {443}}, got)
}

// The reconciler never deletes a policy, so removing the last limit must overwrite the old allow
// rules. An egress policy without rules admits nothing.
func TestEgressPortLimits_leaveAnEmptyPolicyWhenUnset(t *testing.T) {
	// Act
	p := policyByName(t, buildNetworkPolicies("env-e1", validConfig()), "allow-egress-port-limited")

	// Assert
	require.Empty(t, p.Spec.Egress)
}

func TestEgressPortLimits_validation(t *testing.T) {
	limit := func(cidr string, ports ...int32) EgressPortLimit { return EgressPortLimit{CIDR: cidr, Ports: ports} }
	cases := map[string][]EgressPortLimit{
		"malformed CIDR":                      {limit("203.0.113.10", 443)},
		"no ports":                            {limit("203.0.113.10/32")},
		"port zero":                           {limit("203.0.113.10/32", 0)},
		"port out of range":                   {limit("203.0.113.10/32", 65536)},
		"inside a built-in deny range":        {limit("10.1.2.3/32", 443)},
		"the cloud metadata address":          {limit("169.254.169.254/32", 80)},
		"covering a built-in deny range":      {limit("0.0.0.0/0", 443)},
		"inside a configured deny range":      {limit("fd00:10::1/128", 443)},
		"two limits on the same addresses":    {limit("203.0.113.0/24", 443), limit("203.0.113.10/32", 6443)},
		"not the network address of the CIDR": {limit("203.0.113.10/24", 443)},
		"an IPv4-mapped IPv6 address":         {limit("::ffff:10.0.0.1/128", 443)},
	}
	for name, limits := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := validConfig()
			cfg.EgressPortLimits = limits

			require.ErrorContains(t, cfg.Validate(), "EgressPortLimits")
		})
	}
	require.NoError(t, limitedConfig().Validate())
}
