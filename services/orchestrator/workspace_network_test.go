package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// everyFeatureConfig turns on every optional policy, so the exclusion test sees all of them.
func everyFeatureConfig() Config {
	cfg := validConfig()
	cfg.RegistryNamespace = "registry"
	cfg.RegistryPodLabels = map[string]string{"app.kubernetes.io/name": "zot"}
	cfg.RegistryPort = 5000
	cfg.KnativeEnabled = true
	cfg.PrometheusNamespace = "monitoring"
	cfg.TenantNATSCIDRs = []string{"10.1.2.3/32"}
	cfg.WorkspacesEnabled = true
	return cfg
}

func workspaceLabels(network string) labels.Set {
	return labels.Set{
		paasv1beta1.LabelWorkloadKind:     paasv1beta1.WorkloadKindWorkspace,
		paasv1beta1.LabelWorkspaceNetwork: network,
	}
}

func selects(t *testing.T, sel metav1.LabelSelector, set labels.Set) bool {
	t.Helper()
	s, err := metav1.LabelSelectorAsSelector(&sel)
	require.NoError(t, err)
	return s.Matches(set)
}

// An allow policy that selects a workspace Pod would open an INTERNET workspace to the cluster:
// only the deny policy of a NONE workspace would still cover the omission.
func TestNetworkPolicies_noAllowPolicyButItsOwnSelectsAWorkspacePod(t *testing.T) {
	for _, network := range []string{paasv1beta1.WorkspaceNetworkLabelNone, paasv1beta1.WorkspaceNetworkLabelAllow} {
		set := workspaceLabels(network)
		for _, p := range buildNetworkPolicies("env-e1", everyFeatureConfig()) {
			if p.Name == "default-deny" || p.Name == workspaceInternetPolicy {
				continue
			}
			require.False(t, selects(t, p.Spec.PodSelector, set), "%s selects a %s workspace", p.Name, network)
			for _, rule := range p.Spec.Ingress {
				requireNoPeerSelects(t, p.Name, rule.From, set)
			}
			for _, rule := range p.Spec.Egress {
				// A peer in another Namespace (kube-system, traefik, ...) cannot be a workspace.
				requireNoPeerSelects(t, p.Name, rule.To, set)
			}
		}
	}
}

func requireNoPeerSelects(t *testing.T, policy string, peers []networkingv1.NetworkPolicyPeer, set labels.Set) {
	t.Helper()
	for _, peer := range peers {
		if peer.PodSelector != nil && peer.NamespaceSelector == nil {
			require.False(t, selects(t, *peer.PodSelector, set), "%s admits a workspace peer", policy)
		}
	}
}

func TestNetworkPolicies_stillSelectOrdinaryWorkloads(t *testing.T) {
	set := labels.Set{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindApplication}
	policies := buildNetworkPolicies("env-e1", everyFeatureConfig())

	require.True(t, selects(t, policyByName(t, policies, "allow-egress-internet").Spec.PodSelector, set))
	require.True(t, selects(t, policyByName(t, policies, "allow-egress-dns").Spec.PodSelector, set))
	// A Pod without the label (a Database, a cert-manager solver) is still covered.
	require.True(t, selects(t, policyByName(t, policies, "allow-same-namespace").Spec.PodSelector, labels.Set{}))
}

func TestCiliumPolicies_theFunctionAllowLeavesWorkspacesOut(t *testing.T) {
	for _, p := range buildCiliumPolicies("env-e1", everyFeatureConfig()) {
		if p.GetName() != "allow-egress-to-own-functions" {
			continue
		}
		exprs, found, err := unstructured.NestedSlice(p.Object, "spec", "endpointSelector", "matchExpressions")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, []any{map[string]any{
			"key": paasv1beta1.LabelWorkloadKind, "operator": "NotIn", "values": []any{paasv1beta1.WorkloadKindWorkspace},
		}}, exprs)
		return
	}
	t.Fatal("allow-egress-to-own-functions is missing")
}

func ciliumByName(t *testing.T, policies []*unstructured.Unstructured, name string) *unstructured.Unstructured {
	t.Helper()
	for _, p := range policies {
		if p.GetName() == name {
			return p
		}
	}
	t.Fatalf("CiliumNetworkPolicy %s is missing", name)
	return nil
}

func TestCiliumPolicies_workspacesDenyIngressAlwaysAndEgressUnlessInternet(t *testing.T) {
	cfg := validConfig()
	cfg.WorkspacesEnabled = true
	policies := buildCiliumPolicies("env-e1", cfg)

	ingress := ciliumByName(t, policies, workspaceDenyIngressPolicy)
	require.Equal(t, map[string]any{
		"endpointSelector": map[string]any{"matchLabels": map[string]any{paasv1beta1.LabelWorkloadKind: "workspace"}},
		"ingressDeny":      []any{map[string]any{"fromEntities": []any{"all"}}},
	}, ingress.Object["spec"])
	// NotIn also selects a Pod that lacks the label, so a missing label closes rather than opens.
	egress := ciliumByName(t, policies, workspaceDenyEgressPolicy)
	require.Equal(t, map[string]any{
		"endpointSelector": map[string]any{
			"matchLabels": map[string]any{paasv1beta1.LabelWorkloadKind: "workspace"},
			"matchExpressions": []any{
				map[string]any{"key": paasv1beta1.LabelWorkspaceNetwork, "operator": "NotIn", "values": []any{"internet"}},
				// A workspace with applicationAccess is left to its own allow policies (ADR-0174).
				map[string]any{"key": paasv1beta1.LabelWorkspaceAccess, "operator": "NotIn", "values": []any{"true"}},
			},
		},
		"egressDeny": []any{map[string]any{"toEntities": []any{"all"}}},
	}, egress.Object["spec"])
}

func TestNetworkPolicies_theWorkspaceInternetAllowReachesOnlyPublicAddressesAndDNS(t *testing.T) {
	cfg := validConfig()
	cfg.WorkspacesEnabled = true
	policies := buildNetworkPolicies("env-e1", cfg)
	p := policyByName(t, policies, workspaceInternetPolicy)

	require.True(t, selects(t, p.Spec.PodSelector, workspaceLabels("internet")))
	require.False(t, selects(t, p.Spec.PodSelector, workspaceLabels("none")))
	require.False(t, selects(t, p.Spec.PodSelector, labels.Set{}))
	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, p.Spec.PolicyTypes)
	internet := policyByName(t, policies, "allow-egress-internet")
	dns := policyByName(t, policies, "allow-egress-dns")
	require.Equal(t, append(append([]networkingv1.NetworkPolicyEgressRule{}, internet.Spec.Egress...), dns.Spec.Egress...), p.Spec.Egress)
}

func TestPolicies_withoutWorkspacesNeitherDenyNorAllowPolicyIsAdded(t *testing.T) {
	cfg := validConfig()

	for _, p := range buildNetworkPolicies("env-e1", cfg) {
		require.NotEqual(t, workspaceInternetPolicy, p.Name)
	}
	require.Empty(t, buildCiliumPolicies("env-e1", cfg))
}
