package stackvalues

// pubsub-admin hands tenants the in-cluster nats-tenant Service as their NATS URL on Kind
// (publicNATSURL), and tenant-nats-egress.yaml opens the egress side for Environment
// Namespaces. The ingress side is nats-tenant's NetworkPolicy, fed by networkPolicy.clientFrom:
// without an entry for Environment Namespaces the Cilium drop is "Policy denied" and a
// workload's connect times out.

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type natsClientPeer struct {
	NamespaceSelector struct {
		MatchExpressions []struct {
			Key      string `yaml:"key"`
			Operator string `yaml:"operator"`
		} `yaml:"matchExpressions"`
	} `yaml:"namespaceSelector"`
	PodSelector map[string]any `yaml:"podSelector"`
}

func TestNatsTenantAdmitsEnvironmentNamespacesWhenTenantsGetTheInClusterURL(t *testing.T) {
	// Arrange
	pubsub, err := os.ReadFile("pubsub-admin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pubsub), "publicNATSURL: nats://nats-tenant.nats-tenant.svc.cluster.local") {
		t.Skip("tenants no longer reach nats-tenant through its Service")
	}
	raw, err := os.ReadFile("nats-tenant.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		NetworkPolicy struct {
			ClientFrom []natsClientPeer `yaml:"clientFrom"`
		} `yaml:"networkPolicy"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}

	// Act
	admitted := false
	for _, p := range v.NetworkPolicy.ClientFrom {
		for _, e := range p.NamespaceSelector.MatchExpressions {
			if e.Key == "paas.dev/project-id" && e.Operator == "Exists" && len(p.PodSelector) == 0 {
				admitted = true
			}
		}
	}

	// Assert
	if !admitted {
		t.Error("networkPolicy.clientFrom of nats-tenant.yaml has no namespaceSelector for Environment Namespaces (paas.dev/project-id Exists): a workload cannot connect to its Topic")
	}
}
