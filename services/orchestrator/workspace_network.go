package orchestrator

import (
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	workspaceDenyIngressPolicy = "deny-workspace-ingress"
	workspaceDenyEgressPolicy  = "deny-workspace-egress"
	workspaceInternetPolicy    = "allow-egress-workspace-internet"
	defaultDenyPolicy          = "default-deny"
)

// Workspace Pods run arbitrary commands on request (ADR-0161), so none of the Environment's
// allowances are theirs: every allow policy leaves them out, and Cilium deny policies (which beat
// any allow) close them as well. Only an INTERNET workspace, or one with applicationAccess (see
// workspace_access.go), gets an allowance of its own.

// notWorkspace is the selector requirement that leaves workspace Pods out. NotIn also matches a
// Pod without the label.
func notWorkspace() metav1.LabelSelectorRequirement {
	return metav1.LabelSelectorRequirement{
		Key: paasv1beta1.LabelWorkloadKind, Operator: metav1.LabelSelectorOpNotIn,
		Values: []string{paasv1beta1.WorkloadKindWorkspace},
	}
}

func withoutWorkspaces(sel metav1.LabelSelector) metav1.LabelSelector {
	out := *sel.DeepCopy()
	out.MatchExpressions = append(out.MatchExpressions, notWorkspace())
	return out
}

// excludeWorkspaces rewrites every allow policy so that it neither selects a workspace Pod nor
// admits one as a same-Namespace peer. It runs over the finished list, so a policy added later is
// covered without having to remember workspaces.
func excludeWorkspaces(policies []*networkingv1.NetworkPolicy) {
	for _, p := range policies {
		if p.Name == defaultDenyPolicy {
			continue
		}
		p.Spec.PodSelector = withoutWorkspaces(p.Spec.PodSelector)
		for i := range p.Spec.Ingress {
			p.Spec.Ingress[i].From = peersWithoutWorkspaces(p.Spec.Ingress[i].From)
		}
		for i := range p.Spec.Egress {
			p.Spec.Egress[i].To = peersWithoutWorkspaces(p.Spec.Egress[i].To)
		}
	}
}

// peersWithoutWorkspaces narrows the peers of the policy's own Namespace (a Pod selector without a
// Namespace selector); other peers cannot be a workspace.
func peersWithoutWorkspaces(peers []networkingv1.NetworkPolicyPeer) []networkingv1.NetworkPolicyPeer {
	var out []networkingv1.NetworkPolicyPeer
	for _, peer := range peers {
		if peer.PodSelector != nil && peer.NamespaceSelector == nil {
			sel := withoutWorkspaces(*peer.PodSelector)
			peer.PodSelector = &sel
		}
		out = append(out, peer)
	}
	return out
}

// buildWorkspaceInternetPolicy gives INTERNET workspaces the same public egress as workloads, plus
// DNS. The port-limited destinations are not included.
func buildWorkspaceInternetPolicy(ns string, internet, dns *networkingv1.NetworkPolicy) *networkingv1.NetworkPolicy {
	p := newPolicy(ns, workspaceInternetPolicy, networkingv1.PolicyTypeEgress)
	p.Spec.PodSelector = metav1.LabelSelector{MatchLabels: map[string]string{
		paasv1beta1.LabelWorkloadKind:     paasv1beta1.WorkloadKindWorkspace,
		paasv1beta1.LabelWorkspaceNetwork: paasv1beta1.WorkspaceNetworkLabelAllow,
	}}
	for _, rule := range append(append([]networkingv1.NetworkPolicyEgressRule{}, internet.Spec.Egress...), dns.Spec.Egress...) {
		p.Spec.Egress = append(p.Spec.Egress, *rule.DeepCopy())
	}
	return p
}

// buildWorkspaceDenyPolicies closes workspace Pods: ingress always, egress unless the Pod is
// labelled for the internet. They are CiliumNetworkPolicies because Kubernetes NetworkPolicy has
// no deny rule.
func buildWorkspaceDenyPolicies(ns string) []*unstructured.Unstructured {
	workspaces := func() map[string]any {
		return map[string]any{"matchLabels": map[string]any{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindWorkspace}}
	}
	// A workspace with applicationAccess is left to the allow policies of its own (ADR-0174):
	// a deny beats every allow, so it could not otherwise reach even the Applications it names.
	notInternet := workspaces()
	notInternet["matchExpressions"] = []any{
		map[string]any{
			"key": paasv1beta1.LabelWorkspaceNetwork, "operator": "NotIn",
			"values": []any{paasv1beta1.WorkspaceNetworkLabelAllow},
		},
		map[string]any{
			"key": paasv1beta1.LabelWorkspaceAccess, "operator": "NotIn",
			"values": []any{paasv1beta1.WorkspaceAccessLabelTrue},
		},
	}
	return []*unstructured.Unstructured{
		newCiliumPolicy(ns, workspaceDenyIngressPolicy, map[string]any{
			"endpointSelector": workspaces(),
			"ingressDeny":      []any{map[string]any{"fromEntities": []any{"all"}}},
		}),
		newCiliumPolicy(ns, workspaceDenyEgressPolicy, map[string]any{
			"endpointSelector": notInternet,
			"egressDeny":       []any{map[string]any{"toEntities": []any{"all"}}},
		}),
	}
}

func newCiliumPolicy(ns, name string, spec map[string]any) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	obj.SetGroupVersionKind(CiliumNetworkPolicyGVK)
	obj.SetNamespace(ns)
	obj.SetName(name)
	return obj
}
