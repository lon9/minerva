package prometheuschart

import (
	"os/exec"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSetArgs = baseSetArgs

type ciliumPolicy struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		EndpointSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"endpointSelector"`
		Ingress []struct {
			FromEndpoints []struct {
				MatchLabels map[string]string `yaml:"matchLabels"`
			} `yaml:"fromEndpoints"`
			FromEntities []string `yaml:"fromEntities"`
			ToPorts      []struct {
				Ports []struct {
					Port string `yaml:"port"`
				} `yaml:"ports"`
			} `yaml:"toPorts"`
		} `yaml:"ingress"`
	} `yaml:"spec"`
}

// policyFor renders the chart into the monitoring namespace and returns who may reach the Pods
// labelled app=<app>, as "namespace/app" (or "entity:x"), and on which ports.
func policyFor(t *testing.T, app string, args ...string) (peers, ports []string) {
	t.Helper()
	out, err := exec.Command("helm", append(append([]string{"template", "r", ".", "-n", "monitoring"}, requiredSetArgs...), args...)...).Output()
	if err != nil {
		t.Fatalf("helm template: %v", err)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(out)))
	for {
		var p ciliumPolicy
		if err := dec.Decode(&p); err != nil {
			break
		}
		if p.Kind != "CiliumNetworkPolicy" || p.Spec.EndpointSelector.MatchLabels["app"] != app {
			continue
		}
		for _, in := range p.Spec.Ingress {
			for _, e := range in.FromEndpoints {
				name := e.MatchLabels["app"]
				if name == "" {
					name = e.MatchLabels["app.kubernetes.io/name"]
				}
				peers = append(peers, e.MatchLabels["k8s:io.kubernetes.pod.namespace"]+"/"+name)
			}
			for _, e := range in.FromEntities {
				peers = append(peers, "entity:"+e)
			}
			for _, to := range in.ToPorts {
				for _, port := range to.Ports {
					ports = append(ports, port.Port)
				}
			}
		}
		sort.Strings(peers)
		return peers, slices.Compact(ports)
	}
	t.Fatalf("no CiliumNetworkPolicy selects app=%s", app)
	return nil, nil
}

func TestOnlyItsReadersReachPrometheus(t *testing.T) {
	peers, ports := policyFor(t, "prometheus")

	want := []string{"entity:kube-apiserver", "entity:remote-node", "flagger-system/flagger", "monitoring/prometheus"}
	if !slices.Equal(peers, want) || !slices.Equal(ports, []string{"9090"}) {
		t.Errorf("peers %v ports %v, want %v on 9090", peers, ports, want)
	}
}

// Alertmanager can silence alerts, so only those that send or silence them may reach it, and the
// apiserver: `minerva-operator clusters verify` sends its test alert through the service proxy.
func TestOnlyProjectAdminPrometheusAndTheAPIServerReachAlertmanager(t *testing.T) {
	peers, ports := policyFor(t, "alertmanager")

	want := []string{"entity:kube-apiserver", "entity:remote-node", "monitoring/prometheus", "project/project-admin"}
	if !slices.Equal(peers, want) || !slices.Equal(ports, []string{"9093"}) {
		t.Errorf("peers %v ports %v, want %v on 9093", peers, ports, want)
	}
}

// Cilium reads a rule with ports and no peer as "from anywhere", so an emptied list must remove
// the rule, not leave it open.
func TestAnEmptyPeerListOpensNothing(t *testing.T) {
	for _, list := range []string{"prometheusFrom", "alertmanagerFrom"} {
		out := renderTemplate(t, "--set-json", "networkPolicy."+list+"=[]")
		if strings.Contains(out, "fromEndpoints:\n      toPorts:") {
			t.Errorf("%s=[] leaves a port rule without a peer", list)
		}
	}
}

// A dedicated Storage or NATS cluster serves /federate to the Platform through its Traefik.
func TestDataClustersLetTheirTraefikFederate(t *testing.T) {
	for _, cluster := range []string{"storage-cluster", "nats-cluster"} {
		peers, _ := policyFor(t, "prometheus", "-f", "../../cluster/"+cluster+"/prometheus-values.yaml")
		if !slices.Contains(peers, "traefik/traefik") {
			t.Errorf("%s: Traefik cannot reach Prometheus, so /federate is down: %v", cluster, peers)
		}
	}
}
