package stackvalues

import (
	"strings"
	"testing"
)

// On Kind an Environment Pod cannot reach the Platform the way production does (a public
// address through the edge): s3.localtest.me resolves to 127.0.0.1 inside the Pod, and the
// NATS URL pubsub-admin hands out is an in-cluster Service the Environment egress rules
// (ADR-0081) do not allow. `stack.sh up` wires both for single-cluster dev.
func TestUpMakesTheStorageHostnameResolveToTraefikInsideThePods(t *testing.T) {
	// Arrange
	stack := readClusterFile(t, "stack.sh")

	// Act / Assert
	for _, want := range []string{
		"wire_tenant_reach",
		"s3.localtest.me.",
		"traefik.traefik.svc.cluster.local.",
	} {
		if !strings.Contains(stack, want) {
			t.Errorf("stack.sh: missing %q", want)
		}
	}
}

func TestUpOpensEnvironmentEgressToTheTenantNATS(t *testing.T) {
	// Arrange
	stack := readClusterFile(t, "stack.sh")
	policy := readClusterFile(t, "tenant-nats-egress.yaml")

	// Act / Assert
	if !strings.Contains(stack, `kubectl apply -f "$HERE/tenant-nats-egress.yaml"`) {
		t.Error("stack.sh must apply tenant-nats-egress.yaml")
	}
	for _, want := range []string{"paas.dev/project-id", "k8s:io.kubernetes.pod.namespace: nats-tenant", `"4222"`} {
		if !strings.Contains(policy, want) {
			t.Errorf("tenant-nats-egress.yaml: missing %q", want)
		}
	}
}
