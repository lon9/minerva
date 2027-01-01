// Package cilium holds the platform's Cilium-only policies, which a standard
// NetworkPolicy cannot express, and a test that keeps them in step with the
// labels the Orchestrator sets.
package cilium

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

type policy struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		EndpointSelector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"endpointSelector"`
		Egress []struct {
			ToEntities []string `json:"toEntities"`
			ToPorts    []any    `json:"toPorts"`
		} `json:"egress"`
		Ingress []any `json:"ingress"`
	} `json:"spec"`
}

func load(t *testing.T, file string) policy {
	t.Helper()
	chart := filepath.Join("..", "..", "helm", "workload-rbac")
	raw, err := exec.Command("helm", "template", "workload-rbac", chart,
		"--show-only", "templates/cilium-"+file).Output()
	require.NoError(t, err, "helm template %s", file)
	var p policy
	require.NoError(t, yaml.Unmarshal(raw, &p))
	return p
}

// A CloudNativePG instance manager must reach the kube-apiserver, but the
// Environment egress rules deny every private range and a standard
// NetworkPolicy ipBlock never matches the kube-apiserver on Cilium (verified on
// the dev cluster: the Pod's SYN to the apiserver node is dropped as
// "Policy denied" whatever CIDR is listed), so it is allowed by entity.
func TestDatabaseAPIServerEgress_opensOnlyTheAPIServerToDatabasePods(t *testing.T) {
	// Act
	p := load(t, "database-apiserver-egress.yaml")

	// Assert
	require.Equal(t, "cilium.io/v2", p.APIVersion)
	require.Equal(t, "CiliumClusterwideNetworkPolicy", p.Kind)
	require.Empty(t, p.Metadata.Namespace, "clusterwide, so it covers every env-* Namespace")
	require.Equal(t,
		map[string]string{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindDatabase},
		p.Spec.EndpointSelector.MatchLabels)
	require.Len(t, p.Spec.Egress, 1)
	require.Equal(t, []string{"kube-apiserver"}, p.Spec.Egress[0].ToEntities)
	require.Empty(t, p.Spec.Egress[0].ToPorts, "the entity is already only the apiserver")
	require.Empty(t, p.Spec.Ingress, "ingress stays with the standard NetworkPolicies")
}
