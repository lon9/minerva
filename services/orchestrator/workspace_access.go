package orchestrator

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// A Workspace with applicationAccess reaches the TCP ports it names of the Applications it names,
// and the DNS of kube-system to resolve them, and nothing else (ADR-0174). The allowance is two
// kinds of NetworkPolicy per Workspace, both owned by it so that they go with it: one on the Pod
// of the Workspace (egress) and one on the Pods of each Application (ingress). An Application that
// is deleted leaves a policy that selects no Pod, which opens nothing.

func workspaceEgressPolicyName(ws *paasv1beta1.Workspace) string { return ws.Name + "-egress" }

func workspaceIngressPolicyName(ws *paasv1beta1.Workspace, applicationRef string) string {
	return ws.Name + "-to-" + applicationRef
}

// workspacePodSelector selects the Pod of one Workspace.
func workspacePodSelector(ws *paasv1beta1.Workspace) metav1.LabelSelector {
	return metav1.LabelSelector{MatchLabels: map[string]string{
		paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindWorkspace,
		paasv1beta1.LabelWorkspaceID:  ws.Name,
	}}
}

func applicationPodSelector(applicationRef string) metav1.LabelSelector {
	return metav1.LabelSelector{MatchLabels: map[string]string{labelSelectorName: applicationRef}}
}

func accessPorts(ports []int32) []networkingv1.NetworkPolicyPort {
	out := make([]networkingv1.NetworkPolicyPort, len(ports))
	for i, p := range ports {
		out[i] = tcpPort(p)
	}
	return out
}

// buildWorkspaceAccessPolicies renders the policies of a Workspace's applicationAccess: the egress
// policy of the Workspace and one ingress policy per Application. Nil when it has none.
func buildWorkspaceAccessPolicies(ws *paasv1beta1.Workspace) []*networkingv1.NetworkPolicy {
	if len(ws.Spec.ApplicationAccess) == 0 {
		return nil
	}
	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	dnsPort := intstr.FromInt32(53)
	egress := newPolicy(ws.Namespace, workspaceEgressPolicyName(ws), networkingv1.PolicyTypeEgress)
	egress.Spec.PodSelector = workspacePodSelector(ws)
	egress.Spec.Egress = []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: namespaceSelector("kube-system"),
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
		}},
		Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dnsPort}, {Protocol: &tcp, Port: &dnsPort}},
	}}
	policies := []*networkingv1.NetworkPolicy{egress}
	for _, a := range ws.Spec.ApplicationAccess {
		target := applicationPodSelector(a.ApplicationRef)
		egress.Spec.Egress = append(egress.Spec.Egress, networkingv1.NetworkPolicyEgressRule{
			To:    []networkingv1.NetworkPolicyPeer{{PodSelector: &target}},
			Ports: accessPorts(a.Ports),
		})
		from := workspacePodSelector(ws)
		ingress := newPolicy(ws.Namespace, workspaceIngressPolicyName(ws, a.ApplicationRef), networkingv1.PolicyTypeIngress)
		ingress.Spec.PodSelector = target
		ingress.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
			From:  []networkingv1.NetworkPolicyPeer{{PodSelector: &from}},
			Ports: accessPorts(a.Ports),
		}}
		policies = append(policies, ingress)
	}
	for _, p := range policies {
		p.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(ws, paasv1beta1.GroupVersion.WithKind("Workspace"))}
	}
	return policies
}

// ensureAccessPolicies creates the policies of the Workspace's applicationAccess, or brings the
// existing ones to the rendered spec. They are in place before the Pod, so it is never open wider
// or closed tighter than asked.
func (r *WorkspaceReconciler) ensureAccessPolicies(ctx context.Context, ws *paasv1beta1.Workspace) error {
	for _, want := range buildWorkspaceAccessPolicies(ws) {
		var have networkingv1.NetworkPolicy
		err := r.reader().Get(ctx, client.ObjectKeyFromObject(want), &have)
		switch {
		case apierrors.IsNotFound(err):
			if err := r.Create(ctx, want); err != nil && !apierrors.IsAlreadyExists(err) {
				return fmt.Errorf("create network policy %s: %w", want.Name, err)
			}
		case err != nil:
			return err
		case !apiequality.Semantic.DeepEqual(have.Spec, want.Spec):
			have.Spec = want.Spec
			if err := r.Update(ctx, &have); err != nil {
				return fmt.Errorf("update network policy %s: %w", want.Name, err)
			}
		}
	}
	return nil
}
