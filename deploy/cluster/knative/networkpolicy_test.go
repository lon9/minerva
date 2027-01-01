package knative

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type networkPolicy struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		PodSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
		PolicyTypes []string `yaml:"policyTypes"`
		Ingress     []struct {
			From []struct {
				NamespaceSelector *struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
				PodSelector *struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port int `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
	} `yaml:"spec"`
}

func loadPolicies(t *testing.T) map[string]networkPolicy {
	t.Helper()
	raw, err := os.ReadFile("networkpolicy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]networkPolicy{}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var p networkPolicy
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Kind != "NetworkPolicy" || p.Metadata.Namespace != "knative-serving" || !slices.Equal(p.Spec.PolicyTypes, []string{"Ingress"}) {
			t.Errorf("%s: want an ingress-only NetworkPolicy in knative-serving, got %+v", p.Metadata.Name, p)
		}
		out[p.Metadata.Name] = p
	}
}

// The activator invokes any Function its headers name, without that Function's authentication.
func TestNetworkPolicies_AdmitOnlyTraefikToTheActivatorAndNobodyElseFromOutside(t *testing.T) {
	policies := loadPolicies(t)
	if len(policies) != 3 {
		t.Fatalf("%d policies, want 3", len(policies))
	}

	internal := policies["knative-serving-internal"].Spec
	if len(internal.PodSelector.MatchLabels) != 0 {
		t.Errorf("the namespace's policy leaves Pods out: %v", internal.PodSelector)
	}
	if len(internal.Ingress) != 1 || len(internal.Ingress[0].From) != 1 || internal.Ingress[0].From[0].NamespaceSelector != nil || internal.Ingress[0].From[0].PodSelector == nil {
		t.Errorf("want the namespace's own Pods only, got %+v", internal.Ingress)
	}

	activator := policies["activator-from-traefik"].Spec
	if activator.PodSelector.MatchLabels["app"] != "activator" || len(activator.Ingress) != 1 || len(activator.Ingress[0].From) != 1 ||
		activator.Ingress[0].From[0].NamespaceSelector == nil || activator.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "traefik" {
		t.Errorf("activator: want Traefik only, got %+v", activator)
	}

	// A webhook that the apiserver cannot reach refuses every change to a Knative object.
	webhook := policies["webhook-from-apiserver"].Spec
	if webhook.PodSelector.MatchLabels["app"] != "webhook" || len(webhook.Ingress) != 1 || len(webhook.Ingress[0].From) != 0 ||
		len(webhook.Ingress[0].Ports) != 1 || webhook.Ingress[0].Ports[0].Port != 8443 {
		t.Errorf("webhook: want 8443 from any source, got %+v", webhook)
	}
}

func TestApplyInstallsTheNetworkPolicies(t *testing.T) {
	raw, err := os.ReadFile("apply.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `kubectl apply -f "$HERE/networkpolicy.yaml"`) {
		t.Error("apply.sh does not apply networkpolicy.yaml")
	}
}
