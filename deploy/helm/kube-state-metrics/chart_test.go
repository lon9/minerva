// Package ksmchart guards the production kube-state-metrics chart (ADR-0087):
// the upstream chart configured so Prometheus' per-Project usage rules
// (deploy/helm/prometheus/rules/project-usage-rules.yml) get their input.
// The tests need helm and, for the first run, the cached/reachable
// prometheus-community repository, because the upstream chart is a
// dependency (charts/ is not committed).
package ksmchart

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func helm(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm %s: %v\nstderr: %s", strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String()
}

func render(t *testing.T, set ...string) string {
	t.Helper()
	helm(t, "dependency", "build")
	return helm(t, append([]string{"template", "kube-state-metrics", ".", "--namespace", "kube-system"}, set...)...)
}

// TestKubeStateMetricsChart_AllowlistsProjectIDLabelOnNamespaces guards the
// one flag the usage rules cannot work without: kube-state-metrics drops
// namespace labels unless allowlisted, and the rules join Pods to Projects
// through kube_namespace_labels{label_paas_dev_project_id}.
func TestKubeStateMetricsChart_AllowlistsProjectIDLabelOnNamespaces(t *testing.T) {
	manifest := render(t)

	if !strings.Contains(manifest, "namespaces=[paas.dev/project-id]") {
		t.Errorf("rendered manifest lacks the project-id namespace label allowlist:\n%s", manifest)
	}
}

// TestKubeStateMetricsChart_AllowlistsPodLabelsTheServiceDimensionNeeds guards
// ADR-0123's service dimension: the usage rules read paas.dev/workload-kind to
// split compute by service and paas.dev/build-id to leave Build Pods out, and
// kube-state-metrics drops Pod labels unless they are allowlisted.
func TestKubeStateMetricsChart_AllowlistsPodLabelsTheServiceDimensionNeeds(t *testing.T) {
	manifest := render(t)

	if !strings.Contains(manifest, "--metric-labels-allowlist=namespaces=[paas.dev/project-id],pods=[paas.dev/workload-kind,paas.dev/build-id]") {
		t.Errorf("rendered manifest lacks the Pod label allowlist (the flag must carry namespaces and pods together):\n%s", manifest)
	}
}

// TestKubeStateMetricsChart_ExportsOnlyTheMetricsTheUsageRulesAndWorkloadObsRead guards
// the per-Pod series count (about 28 -> 7, ADR-0123 Phase 0 M5). The one Deployment series is
// workloadobs's ready-replica count and the unavailable-replica count behind
// DeploymentReplicasUnavailable; both are a few series per Deployment, not per Pod.
func TestKubeStateMetricsChart_ExportsOnlyTheMetricsTheUsageRulesAndWorkloadObsRead(t *testing.T) {
	manifest := render(t)

	const want = "--metric-allowlist=kube_namespace_labels,kube_pod_labels,kube_pod_status_phase,kube_pod_container_resource_requests,kube_deployment_status_replicas_ready,kube_deployment_status_replicas_unavailable,kube_cronjob_status_last_successful_time,kube_cronjob_created,kube_pod_status_unschedulable,kube_node_status_allocatable"
	if !strings.Contains(manifest, want) {
		t.Errorf("rendered manifest lacks %q:\n%s", want, manifest)
	}
}

// TestKubeStateMetricsChart_ServiceMatchesPrometheusScrapeTarget guards the
// drift between this chart's Service and the target the Prometheus chart
// scrapes.
func TestKubeStateMetricsChart_ServiceMatchesPrometheusScrapeTarget(t *testing.T) {
	data, err := os.ReadFile("../prometheus/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		ScrapeTargets []struct {
			Job    string `yaml:"job"`
			Target string `yaml:"target"`
		} `yaml:"scrapeTargets"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, s := range values.ScrapeTargets {
		if s.Job == "kube-state-metrics" {
			target = s.Target
		}
	}
	if target == "" {
		t.Fatal("prometheus chart has no kube-state-metrics scrape target")
	}

	manifest := render(t)
	var svcName string
	for _, doc := range strings.Split(manifest, "\n---\n") {
		var obj struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name      string `yaml:"name"`
				Namespace string `yaml:"namespace"`
			} `yaml:"metadata"`
			Spec struct {
				Ports []struct {
					Port int `yaml:"port"`
				} `yaml:"ports"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal([]byte(doc), &obj) != nil || obj.Kind != "Service" {
			continue
		}
		svcName = obj.Metadata.Name
		want := obj.Metadata.Name + "." + obj.Metadata.Namespace + ".svc.cluster.local:" + strconv.Itoa(obj.Spec.Ports[0].Port)
		if target != want {
			t.Errorf("prometheus scrapes %q, chart's Service is %q", target, want)
		}
	}
	if svcName == "" {
		t.Fatal("no Service rendered")
	}
}

// TestKubeStateMetricsChart_CollectsOnlyWhatTheUsageRulesNeed guards the
// resource-minimization decision: restrict collectors to pods, namespaces and
// deployments (workloadobs's ready replicas) instead of the default full set.
func TestKubeStateMetricsChart_CollectsOnlyWhatTheUsageRulesNeed(t *testing.T) {
	manifest := render(t)

	if !strings.Contains(manifest, "--resources=namespaces,pods,deployments,cronjobs,nodes") {
		t.Errorf("rendered manifest does not restrict --resources to namespaces,pods,deployments:\n%s", manifest)
	}
}
