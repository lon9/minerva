// Jaeger, the Collector and kube-state-metrics authenticate nobody, so their NetworkPolicies name who
// may connect. A sender left out loses its traces without an error: the list is checked against the
// releases that export.
package stackvalues

import (
	"testing"
)

type policyPeer struct{ namespace, podApp string }

// ingressPeers are the peers a release's one NetworkPolicy admits to port, and whether it admits
// anything else.
func ingressPeers(t *testing.T, name string, port any) (peers []policyPeer, only bool) {
	t.Helper()
	r, _ := execRelease(t, name)
	policies := 0
	only = true
	for _, o := range renderRelease(t, r) {
		if o.Kind != "NetworkPolicy" {
			continue
		}
		policies++
		for _, rule := range o.Spec.Ingress {
			for _, p := range rule.Ports {
				if p.Port != port {
					only = false
				}
			}
			if len(rule.From) == 0 || len(rule.Ports) == 0 {
				t.Errorf("%s: a rule without peers or ports admits everybody: %+v", name, rule)
			}
			for _, from := range rule.From {
				app := from.PodSelector.MatchLabels["app"]
				peers = append(peers, policyPeer{from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"], app})
			}
		}
	}
	if policies != 1 {
		t.Fatalf("%s renders %d NetworkPolicies, want 1", name, policies)
	}
	return peers, only
}

func TestCollectorAdmitsEveryReleaseThatExportsTraces(t *testing.T) {
	peers, only := ingressPeers(t, "otel-collector", asInt(lookupAny(chartDefaults(t, "otel-collector"), "service.otlpGrpcPort")))
	if !only {
		t.Error("the Collector's policy opens more than its gRPC port, which every exporter uses")
	}
	admitted := map[string]bool{}
	for _, p := range peers {
		if p.namespace == "" {
			t.Errorf("a peer without a namespace: %+v", p)
		}
		admitted[p.namespace] = true
	}

	wanted := map[string]bool{"traefik": true} // the edge, and the way in for a workload cluster
	for _, r := range otlpExporters(t) {
		wanted[r.namespace] = true
	}
	for ns := range wanted {
		if !admitted[ns] {
			t.Errorf("namespace %s exports traces, but the Collector does not admit it", ns)
		}
	}
	for ns := range admitted {
		if !wanted[ns] {
			t.Errorf("the Collector admits namespace %s, which exports nothing", ns)
		}
	}
}

func TestJaegerAdmitsTheCollectorOnly(t *testing.T) {
	peers, only := ingressPeers(t, "jaeger", asInt(lookupAny(chartDefaults(t, "jaeger"), "service.otlpGrpcPort")))
	if !only || len(peers) != 1 || peers[0].podApp != "otel-collector" {
		t.Errorf("peers = %+v (only the gRPC port: %v), want the Collector alone: the UI shows every tenant's traces", peers, only)
	}
}

func TestKubeStateMetricsAdmitsPrometheusOnly(t *testing.T) {
	peers, only := ingressPeers(t, "kube-state-metrics", "http")
	if !only || len(peers) != 1 || peers[0] != (policyPeer{"monitoring", "prometheus"}) {
		t.Errorf("peers = %+v (only the metrics port: %v), want the platform's Prometheus alone", peers, only)
	}
	// The subchart's policy also covers egress: without a rule it cuts off the apiserver it reads.
	if egress, _ := lookupAny(chartDefaults(t, "kube-state-metrics"), "kube-state-metrics.networkPolicy.egress").([]any); len(egress) != 1 {
		t.Errorf("egress = %v, want one rule that allows all", egress)
	}
}
