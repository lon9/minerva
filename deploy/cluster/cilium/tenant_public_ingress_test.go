package cilium

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

const publicIngressTemplate = "templates/cilium-tenant-public-ingress-egress.yaml"

func helmTemplate(args ...string) (string, error) {
	chart := filepath.Join("..", "..", "helm", "workload-rbac")
	out, err := exec.Command("helm", append([]string{"template", "workload-rbac", chart}, args...)...).CombinedOutput()
	return string(out), err
}

// traefikContainerPort reads the port a tenant entry point listens on in the Traefik Pod.
func traefikContainerPort(t *testing.T, entryPoint string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "helm", "traefik", "values.yaml"))
	require.NoError(t, err)
	var values struct {
		Traefik struct {
			Ports map[string]struct {
				Port int `json:"port"`
			} `json:"ports"`
		} `json:"traefik"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &values))
	port := values.Traefik.Ports[entryPoint].Port
	require.NotZero(t, port, "traefik.ports.%s.port", entryPoint)
	return strconv.Itoa(port)
}

func TestTenantPublicIngressEgress_isOffUnlessAsked(t *testing.T) {
	// Act
	out, err := helmTemplate()

	// Assert
	require.NoError(t, err, out)
	assert.NotContains(t, out, "tenant-public-ingress-egress")
}

// SEC-018: Cilium matches no ipBlock against a cluster's own nodes, so a tenant cannot reach what
// its cluster publishes. The policy opens the nodes' web ports by entity and, because a hostPort on
// the client's own node is judged as the controller Pod, that Pod's two tenant entry points. The
// whole spec is compared: anything more is more than tenants may reach.
func TestTenantPublicIngressEgress_opensOnlyTheWebPortsAndTheTenantEntryPoints(t *testing.T) {
	// Arrange
	apps, appsHTTP := traefikContainerPort(t, "apps"), traefikContainerPort(t, "appshttp")
	want := `
enableDefaultDeny: {egress: false, ingress: false}
endpointSelector:
  matchExpressions:
    - {key: "k8s:io.cilium.k8s.namespace.labels.paas.dev/project-id", operator: Exists}
    # A Workspace Pod reaches nothing it did not ask for (ADR-0161).
    - {key: "k8s:paas.dev/workload-kind", operator: NotIn, values: [workspace]}
egress:
  - toEntities: [host, remote-node]
    toPorts:
      - ports: [{port: "80", protocol: TCP}, {port: "443", protocol: TCP}]
  - toEndpoints:
      - matchLabels:
          "k8s:io.kubernetes.pod.namespace": edge
          "k8s:app.kubernetes.io/name": traefik
    toPorts:
      - ports: [{port: "` + apps + `", protocol: TCP}, {port: "` + appsHTTP + `", protocol: TCP}]
`

	// Act
	out, err := helmTemplate("--show-only", publicIngressTemplate,
		"--set", "tenantPublicIngress.enabled=true", "--set", "tenantPublicIngress.traefikNamespace=edge")

	// Assert
	require.NoError(t, err, out)
	var got struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Spec map[string]any `json:"spec"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &got))
	assert.Equal(t, "CiliumClusterwideNetworkPolicy", got.Kind)
	assert.Equal(t, "tenant-public-ingress-egress", got.Metadata.Name)
	assert.Empty(t, got.Metadata.Namespace)
	var spec map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(want), &spec))
	assert.Equal(t, spec, got.Spec)
}

// Without a namespace the selector would name no controller, or, left out, every namespace's.
func TestTenantPublicIngressEgress_requiresTheControllersNamespace(t *testing.T) {
	// Act
	out, err := helmTemplate("--set", "tenantPublicIngress.enabled=true", "--set", "tenantPublicIngress.traefikNamespace=")

	// Assert
	require.Error(t, err)
	assert.True(t, strings.Contains(out, "tenantPublicIngress.traefikNamespace"), out)
}
