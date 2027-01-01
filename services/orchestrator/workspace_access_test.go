package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func accessWorkspace() *paasv1beta1.Workspace {
	return &paasv1beta1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-0000000001", Namespace: "env-e1", UID: "u1"},
		Spec: paasv1beta1.WorkspaceSpec{ApplicationAccess: []paasv1beta1.WorkspaceApplicationAccess{
			{ApplicationRef: "app-aaaaaaaaaa", Name: "postgres", Ports: []int32{5432}},
			{ApplicationRef: "app-bbbbbbbbbb", Name: "proxy", Ports: []int32{3128, 8080}},
		}},
	}
}

func TestBuildWorkspaceAccessPolicies_withoutAccessThereAreNone(t *testing.T) {
	// Arrange
	ws := accessWorkspace()
	ws.Spec.ApplicationAccess = nil

	// Act / Assert
	assert.Empty(t, buildWorkspaceAccessPolicies(ws))
}

func TestBuildWorkspaceAccessPolicies_egressReachesOnlyTheNamedPortsAndDNS(t *testing.T) {
	// Arrange / Act
	policies := buildWorkspaceAccessPolicies(accessWorkspace())

	// Assert
	require.Len(t, policies, 3)
	egress := policies[0]
	assert.Equal(t, "ws-0000000001-egress", egress.Name)
	assert.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, egress.Spec.PolicyTypes)
	assert.Equal(t, map[string]string{
		paasv1beta1.LabelWorkloadKind: "workspace", paasv1beta1.LabelWorkspaceID: "ws-0000000001",
	}, egress.Spec.PodSelector.MatchLabels)
	require.Len(t, egress.Spec.Egress, 3, "DNS plus one rule per application")
	assert.Equal(t, "kube-dns", egress.Spec.Egress[0].To[0].PodSelector.MatchLabels["k8s-app"])
	postgres := egress.Spec.Egress[1]
	assert.Equal(t, map[string]string{labelSelectorName: "app-aaaaaaaaaa"}, postgres.To[0].PodSelector.MatchLabels)
	assert.Nil(t, postgres.To[0].NamespaceSelector, "only the policy's own Namespace")
	require.Len(t, postgres.Ports, 1)
	assert.EqualValues(t, 5432, postgres.Ports[0].Port.IntValue())
	assert.Len(t, egress.Spec.Egress[2].Ports, 2)
}

func TestBuildWorkspaceAccessPolicies_eachApplicationAdmitsOnlyThisWorkspaceOnItsPorts(t *testing.T) {
	// Arrange / Act
	policies := buildWorkspaceAccessPolicies(accessWorkspace())

	// Assert
	ingress := policies[1]
	assert.Equal(t, "ws-0000000001-to-app-aaaaaaaaaa", ingress.Name)
	assert.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, ingress.Spec.PolicyTypes)
	assert.Equal(t, map[string]string{labelSelectorName: "app-aaaaaaaaaa"}, ingress.Spec.PodSelector.MatchLabels)
	require.Len(t, ingress.Spec.Ingress, 1)
	from := ingress.Spec.Ingress[0].From
	require.Len(t, from, 1)
	assert.Equal(t, "ws-0000000001", from[0].PodSelector.MatchLabels[paasv1beta1.LabelWorkspaceID])
	assert.Len(t, ingress.Spec.Ingress[0].Ports, 1)
	for _, p := range policies {
		require.Len(t, p.OwnerReferences, 1, p.Name)
		assert.Equal(t, "Workspace", p.OwnerReferences[0].Kind, "the policies go with the workspace")
	}
}

func TestBuildWorkspacePod_LabelsItsIdentityAndAccess(t *testing.T) {
	// Arrange
	withAccess, without := accessWorkspace(), accessWorkspace()
	without.Spec.ApplicationAccess = nil

	// Act
	podWith, podWithout := buildWorkspacePod(withAccess), buildWorkspacePod(without)

	// Assert
	assert.Equal(t, "ws-0000000001", podWith.Labels[paasv1beta1.LabelWorkspaceID])
	assert.Equal(t, "true", podWith.Labels[paasv1beta1.LabelWorkspaceAccess])
	assert.NotContains(t, podWithout.Labels, paasv1beta1.LabelWorkspaceAccess)
}

func TestWorkspaceReconciler_createsTheAccessPoliciesWithThePod(t *testing.T) {
	// Arrange
	ws := newWorkspace(func(w *paasv1beta1.Workspace) { w.Spec.ApplicationAccess = accessWorkspace().Spec.ApplicationAccess })
	c := wsClient(t, append(denyPolicies(), ws)...)

	// Act
	reconcileWS(t, c)
	reconcileWS(t, c)

	// Assert
	pod, err := getPod(t, c)
	require.NoError(t, err)
	assert.Equal(t, "true", pod.Labels[paasv1beta1.LabelWorkspaceAccess])
	var policies networkingv1.NetworkPolicyList
	require.NoError(t, c.List(context.Background(), &policies, client.InNamespace(wsNamespace)))
	names := []string{}
	for _, p := range policies.Items {
		names = append(names, p.Name)
	}
	assert.ElementsMatch(t, []string{wsName + "-egress", wsName + "-to-app-aaaaaaaaaa", wsName + "-to-app-bbbbbbbbbb"}, names)
}

func TestWorkspaceReconciler_aWorkspaceWithoutAccessGetsNoPolicyOfItsOwn(t *testing.T) {
	// Arrange
	c := wsClient(t, append(denyPolicies(), newWorkspace(nil))...)

	// Act
	reconcileWS(t, c)

	// Assert
	var policies networkingv1.NetworkPolicyList
	require.NoError(t, c.List(context.Background(), &policies, client.InNamespace(wsNamespace)))
	assert.Empty(t, policies.Items)
}
