package victorialogschart

import (
	"os/exec"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSetArgs = []string{requiredImage}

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

// VictoriaLogs holds every tenant's logs and authenticates nobody: only its writer, its scraper and
// the apiserver (whose service proxy carries workloadobs-admin's queries) may reach it.
func TestOnlyTheCollectorPrometheusAndTheAPIServerReachVictoriaLogs(t *testing.T) {
	peers, ports := policyFor(t, "victorialogs")

	want := []string{"entity:kube-apiserver", "entity:remote-node", "monitoring/log-collector", "monitoring/prometheus"}
	if !slices.Equal(peers, want) || !slices.Equal(ports, []string{"9428"}) {
		t.Errorf("peers %v ports %v, want %v on 9428", peers, ports, want)
	}
}

// Cilium reads a rule with ports and no peer as "from anywhere", so an emptied list must remove
// the rule, not leave it open.
func TestAnEmptyWriterListOpensNothing(t *testing.T) {
	out, err := render(t, requiredImage, "--set-json=networkPolicy.ingressFrom=[]")
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(out, "fromEndpoints:\n      toPorts:") {
		t.Error("ingressFrom=[] leaves a port rule without a peer")
	}
}
