package helm

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// replicatedStores are the charts whose StatefulSets keep copies of the same data on their own
// volumes. Two copies on one node are both lost with it.
var replicatedStores = map[string]struct {
	values       []string
	statefulSets []string
}{
	"nats":        {[]string{"../dev/cluster/stack-values/nats.yaml"}, []string{"nats"}},
	"nats-tenant": {[]string{"../dev/cluster/stack-values/nats-tenant.yaml"}, []string{"nats-tenant"}},
	"clickhouse":  {[]string{"../dev/cluster/stack-values/clickhouse.yaml"}, []string{"clickhouse", "keeper"}},
	"seaweedfs": {
		[]string{"../examples/platform/seaweedfs.yaml"},
		[]string{"seaweedfs-master", "seaweedfs-volume", "seaweedfs-filer"},
	},
}

type podAffinityTerm struct {
	TopologyKey   string `yaml:"topologyKey"`
	LabelSelector struct {
		MatchLabels map[string]string `yaml:"matchLabels"`
	} `yaml:"labelSelector"`
}

type statefulSet struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Selector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"selector"`
		Template struct {
			Spec struct {
				Affinity struct {
					PodAntiAffinity struct {
						Required  []podAffinityTerm `yaml:"requiredDuringSchedulingIgnoredDuringExecution"`
						Preferred []struct {
							Weight int             `yaml:"weight"`
							Term   podAffinityTerm `yaml:"podAffinityTerm"`
						} `yaml:"preferredDuringSchedulingIgnoredDuringExecution"`
					} `yaml:"podAntiAffinity"`
				} `yaml:"affinity"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func templateStore(chart string, extra ...string) ([]byte, error) {
	args := []string{"template", "r", chart, "-n", "ns"}
	for _, f := range replicatedStores[chart].values {
		args = append(args, "-f", f)
	}
	return exec.Command("helm", append(args, extra...)...).CombinedOutput()
}

func renderStatefulSets(t *testing.T, chart string, extra ...string) map[string]statefulSet {
	t.Helper()
	out, err := templateStore(chart, extra...)
	if err != nil {
		t.Fatalf("helm template %s: %v\n%s", chart, err, out)
	}
	sets := map[string]statefulSet{}
	dec := yaml.NewDecoder(bytes.NewReader(out))
	for {
		var s statefulSet
		if err := dec.Decode(&s); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("%s: %v", chart, err)
		}
		if s.Kind == "StatefulSet" {
			sets[s.Metadata.Name] = s
		}
	}
	return sets
}

func checkTerm(t *testing.T, name string, term podAffinityTerm, want map[string]string) {
	t.Helper()
	if term.TopologyKey != "kubernetes.io/hostname" {
		t.Errorf("%s: topologyKey = %q, want one per node", name, term.TopologyKey)
	}
	if len(want) == 0 || len(term.LabelSelector.MatchLabels) != len(want) {
		t.Errorf("%s: selector = %v, want its own Pods %v", name, term.LabelSelector.MatchLabels, want)
	}
	for k, v := range want {
		if term.LabelSelector.MatchLabels[k] != v {
			t.Errorf("%s: selector = %v, want its own Pods %v", name, term.LabelSelector.MatchLabels, want)
		}
	}
}

// preferred still schedules on a one-node Kind cluster.
func TestReplicatedStoresPreferSeparateNodesByDefault(t *testing.T) {
	for chart, c := range replicatedStores {
		t.Run(chart, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(chart, "values.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			var defaults struct {
				PodAntiAffinity string `yaml:"podAntiAffinity"`
			}
			if err := yaml.Unmarshal(raw, &defaults); err != nil {
				t.Fatal(err)
			}
			if defaults.PodAntiAffinity != "preferred" {
				t.Errorf("default podAntiAffinity = %q, want preferred", defaults.PodAntiAffinity)
			}

			sets := renderStatefulSets(t, chart, "--set", "podAntiAffinity="+defaults.PodAntiAffinity)
			for _, name := range c.statefulSets {
				a := sets[name].Spec.Template.Spec.Affinity.PodAntiAffinity
				if len(a.Required) != 0 || len(a.Preferred) != 1 {
					t.Fatalf("%s: podAntiAffinity = %+v, want one preferred term", name, a)
				}
				checkTerm(t, name, a.Preferred[0].Term, sets[name].Spec.Selector.MatchLabels)
			}
		})
	}
}

func TestReplicatedStoresNeverShareANodeWhenRequired(t *testing.T) {
	for chart, c := range replicatedStores {
		t.Run(chart, func(t *testing.T) {
			sets := renderStatefulSets(t, chart, "--set", "podAntiAffinity=required")
			if len(sets) != len(c.statefulSets) {
				t.Errorf("StatefulSets = %d, want %v: list a new one here", len(sets), c.statefulSets)
			}
			for _, name := range c.statefulSets {
				a := sets[name].Spec.Template.Spec.Affinity.PodAntiAffinity
				if len(a.Required) != 1 || len(a.Preferred) != 0 {
					t.Fatalf("%s: podAntiAffinity = %+v, want one required term", name, a)
				}
				checkTerm(t, name, a.Required[0], sets[name].Spec.Selector.MatchLabels)
			}
		})
	}
}

func TestReplicatedStoresRejectAnUnknownAntiAffinity(t *testing.T) {
	for chart := range replicatedStores {
		t.Run(chart, func(t *testing.T) {
			out, err := templateStore(chart, "--set", "podAntiAffinity=always")
			if err == nil {
				t.Fatal("rendered with podAntiAffinity=always")
			}
			if !strings.Contains(string(out), "podAntiAffinity must be preferred or required") {
				t.Errorf("error does not name the value: %s", out)
			}
		})
	}
}

func TestAntiAffinityTemplateIsIdenticalAcrossCharts(t *testing.T) {
	const file = "_pod_anti_affinity.tpl"
	ref, err := os.ReadFile(filepath.Join("nats", "templates", file))
	if err != nil {
		t.Fatal(err)
	}
	for chart := range replicatedStores {
		got, err := os.ReadFile(filepath.Join(chart, "templates", file))
		if err != nil {
			t.Errorf("%s: %v", chart, err)
			continue
		}
		if want := strings.ReplaceAll(string(ref), `"nats.`, `"`+chart+`.`); string(got) != want {
			t.Errorf("%s: templates/%s differs from the shared template", chart, file)
		}
	}
}
