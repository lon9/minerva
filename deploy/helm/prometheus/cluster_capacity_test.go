package prometheuschart

import (
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ADR-0146 section 4: reserved quota is judged on the Platform, the physical
// limits by each cluster's own Prometheus.

const (
	capacityRuleMount = "mountPath: /etc/prometheus/rules/cluster-capacity-alerts.yml"
	physicalRuleMount = "mountPath: /etc/prometheus/rules/cluster-physical-alerts.yml"
)

func TestPrometheusChart_LoadsTheClusterCapacityAndPhysicalRules(t *testing.T) {
	out := renderTemplate(t)

	for _, want := range []string{
		"cluster-capacity-alerts.yml: |", capacityRuleMount, "alert: ClusterStandbyNeeded",
		"cluster-physical-alerts.yml: |", physicalRuleMount, "alert: ClusterPodsUnschedulable",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart has no %q", want)
		}
	}
}

// A workload-only cluster runs neither project-admin nor metering-admin: the
// rules that read their gauges would raise "no metrics" there for good. Its
// physical limits are still watched.
func TestPrometheusChart_PlatformRulesCanBeLeftOutOfAWorkloadCluster(t *testing.T) {
	out := renderTemplate(t, "--set", "platformAlerts.enabled=false")

	for _, unwanted := range []string{
		"cluster-capacity-alerts.yml", "ClusterCapacityMetricsMissing",
		"metering-alerts.yml", "MeteringCollectionMetricsMissing",
	} {
		if strings.Contains(out, unwanted) {
			t.Errorf("rendered chart still has %q", unwanted)
		}
	}
	if !strings.Contains(out, physicalRuleMount) {
		t.Errorf("rendered chart lost the physical rules")
	}
}

// Every cluster's alerts reach the same channel, so each must say which cluster
// it is. The label is not "cluster": the capacity gauges already use that one for
// the cluster they describe.
func TestPrometheusChart_AlertsNameTheirCluster(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"the bundled cluster by default": {nil, "default"},
		"a workload cluster by its id":   {[]string{"--set", "clusterID=w1"}, "w1"},
	} {
		t.Run(name, func(t *testing.T) {
			cm := renderOne[configMap](t, "ConfigMap", tc.args...)
			var cfg struct {
				Global struct {
					ExternalLabels map[string]string `yaml:"external_labels"`
				} `yaml:"global"`
			}
			if err := yaml.Unmarshal([]byte(cm.Data.Config), &cfg); err != nil {
				t.Fatalf("unmarshal prometheus.yml: %v", err)
			}

			if got := cfg.Global.ExternalLabels["minerva_cluster"]; got != tc.want {
				t.Errorf("external label minerva_cluster = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPrometheusChart_RefusesAnEmptyClusterID(t *testing.T) {
	out, err := helmTemplateError(t, "--set", "clusterID=")

	if err == nil || !strings.Contains(out, "clusterID") {
		t.Errorf("helm template = %v, %q; want a failure naming clusterID", err, out)
	}
}

// The physical rules read these two families; without both the allowlist here and
// in the kube-state-metrics chart, the rules would never fire.
func TestPrometheusChart_KeepsTheSeriesThePhysicalRulesRead(t *testing.T) {
	cfg := renderPrometheusConfig(t)

	var kept string
	for _, job := range cfg.ScrapeConfigs {
		if job.JobName != "kube-state-metrics" {
			continue
		}
		for _, r := range job.MetricRelabelConfigs {
			if r.Action == "keep" {
				kept = r.Regex
			}
		}
	}
	for _, family := range []string{"kube_pod_status_unschedulable", "kube_node_status_allocatable"} {
		if !strings.Contains("|"+kept+"|", "|"+family+"|") {
			t.Errorf("kube-state-metrics keeps %q, which has no %s", kept, family)
		}
	}
}

// helmTemplateError renders the chart expecting it to be refused, and returns
// what helm printed.
func helmTemplateError(t *testing.T, setArgs ...string) (string, error) {
	t.Helper()
	args := append(append([]string{"template", "prometheus", "."}, baseSetArgs...), setArgs...)
	out, err := exec.Command("helm", args...).CombinedOutput()
	return string(out), err
}
