// Package networkpolicies holds K8s NetworkPolicies for IAM's closed-off
// surfaces and a test that guards them against accidental relaxation
// (design doc 7章: "Hydra Admin API...へのアクセスは、K8s NetworkPolicyで
// IAM AdminのPodラベルからのみ到達可能に制限する（閉域化）").
package networkpolicies

import (
	"bytes"
	"os/exec"
	"testing"

	"gopkg.in/yaml.v3"
)

type labelSelector struct {
	MatchLabels map[string]string `yaml:"matchLabels"`
}

type networkPolicy struct {
	Kind string `yaml:"kind"`
	Spec struct {
		PodSelector labelSelector `yaml:"podSelector"`
		PolicyTypes []string      `yaml:"policyTypes"`
		Ingress     []struct {
			From []struct {
				PodSelector       *labelSelector `yaml:"podSelector"`
				NamespaceSelector *labelSelector `yaml:"namespaceSelector"`
				IPBlock           *struct {
					CIDR string `yaml:"cidr"`
				} `yaml:"ipBlock"`
			} `yaml:"from"`
			Ports []struct {
				Port     int    `yaml:"port"`
				Protocol string `yaml:"protocol"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
	} `yaml:"spec"`
}

func renderHydraAdminAPIPolicy(t *testing.T) networkPolicy {
	t.Helper()
	cmd := exec.Command("helm", "template", "iam-network-policies", ".",
		"-s", "templates/hydra-admin-api.yaml")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\nstderr: %s", err, stderr.String())
	}
	var np networkPolicy
	if err := yaml.Unmarshal(stdout.Bytes(), &np); err != nil {
		t.Fatalf("unmarshal rendered manifest: %v\nmanifest:\n%s", err, stdout.String())
	}
	return np
}

// TestHydraAdminAPIPolicy_TargetsHydraAdminPods guards that the policy
// governs ingress to the Hydra Admin API's own Pods, not some other
// workload.
func TestHydraAdminAPIPolicy_TargetsHydraAdminPods(t *testing.T) {
	np := renderHydraAdminAPIPolicy(t)
	if np.Kind != "NetworkPolicy" {
		t.Fatalf("kind = %q, want %q", np.Kind, "NetworkPolicy")
	}
	if got := np.Spec.PodSelector.MatchLabels["app.kubernetes.io/name"]; got != "hydra" {
		t.Fatalf("podSelector app.kubernetes.io/name = %q, want %q", got, "hydra")
	}
	if got := np.Spec.PodSelector.MatchLabels["app.kubernetes.io/component"]; got != "admin" {
		t.Fatalf("podSelector app.kubernetes.io/component = %q, want %q", got, "admin")
	}
}

// TestHydraAdminAPIPolicy_AllowsOnlyIAMAdminPods guards the closed-off
// access requirement itself: the only permitted ingress source must be a
// podSelector matching IAM Admin's labels (never an ipBlock or a
// podSelector with no matchLabels, either of which would defeat the
// closure design doc 7 calls for).
func TestHydraAdminAPIPolicy_AllowsOnlyIAMAdminPods(t *testing.T) {
	np := renderHydraAdminAPIPolicy(t)

	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("len(spec.ingress) = %d, want exactly 1 rule", len(np.Spec.Ingress))
	}
	rule := np.Spec.Ingress[0]

	if len(rule.From) != 1 {
		t.Fatalf("len(ingress[0].from) = %d, want exactly 1 peer", len(rule.From))
	}
	peer := rule.From[0]

	if peer.IPBlock != nil {
		t.Fatalf("ingress[0].from[0].ipBlock is set (%+v), want only a podSelector: an ipBlock would bypass the Pod-label-based closure design doc 7 requires", peer.IPBlock)
	}
	if peer.PodSelector == nil {
		t.Fatal("ingress[0].from[0].podSelector is unset, want it to select IAM Admin's Pods")
	}
	if len(peer.PodSelector.MatchLabels) == 0 {
		t.Fatal("ingress[0].from[0].podSelector.matchLabels is empty, which matches all Pods in the namespace (not closed off to IAM Admin)")
	}
	// `app` is the label the iam-admin chart puts on its Pods.
	if got := peer.PodSelector.MatchLabels["app"]; got != "iam-admin" {
		t.Fatalf("ingress[0].from[0].podSelector app = %q, want %q", got, "iam-admin")
	}
	// Hydra runs in its own namespace, so a podSelector alone (which only
	// matches the policy's own namespace) would block IAM Admin.
	if peer.NamespaceSelector == nil {
		t.Fatal("ingress[0].from[0].namespaceSelector is unset: the peer would only match Hydra's own namespace, blocking IAM Admin in iam")
	}
	if got := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != "iam" {
		t.Fatalf("ingress[0].from[0].namespaceSelector kubernetes.io/metadata.name = %q, want %q", got, "iam")
	}
}

// TestHydraAdminAPIPolicy_RestrictsToAdminPort guards against the ingress
// rule accidentally opening every port on the Hydra Admin API Pods (an
// empty ports list in a NetworkPolicy ingress rule means "all ports").
func TestHydraAdminAPIPolicy_RestrictsToAdminPort(t *testing.T) {
	np := renderHydraAdminAPIPolicy(t)
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("len(spec.ingress) = %d, want exactly 1 rule", len(np.Spec.Ingress))
	}
	ports := np.Spec.Ingress[0].Ports
	if len(ports) != 1 {
		t.Fatalf("len(ingress[0].ports) = %d, want exactly 1 (an empty list allows all ports)", len(ports))
	}
	if ports[0].Port != 4445 {
		t.Fatalf("ingress[0].ports[0].port = %d, want %d (Hydra's Admin API port)", ports[0].Port, 4445)
	}
	if ports[0].Protocol != "TCP" {
		t.Fatalf("ingress[0].ports[0].protocol = %q, want %q", ports[0].Protocol, "TCP")
	}
}
