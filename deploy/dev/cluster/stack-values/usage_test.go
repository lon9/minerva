package stackvalues

// The per-Project usage pipeline (kube-state-metrics -> Prometheus recording
// rules, ADR-0123; docs/todo/kind-stack-exec-platform-implementation-todo.md, Phase 5).
// The Prometheus chart scrapes kube-state-metrics by a fixed Service address, so
// a release in another namespace only shows up as empty paas:project_* series.

import (
	"fmt"
	"os"
	"regexp"
	"testing"
)

func TestUsageKubeStateMetricsRunsWhereTheScrapeTargetIs(t *testing.T) {
	// Arrange
	ksm, _ := execRelease(t, "kube-state-metrics")
	chart, err := os.ReadFile("../../../helm/prometheus/values.yaml")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	m := regexp.MustCompile(`target: (kube-state-metrics\.[a-z0-9-]+\.svc\.cluster\.local:\d+)`).FindStringSubmatch(string(chart))

	// Assert
	if m == nil {
		t.Fatal("the Prometheus chart has no kube-state-metrics scrape target")
	}
	if want := fmt.Sprintf("kube-state-metrics.%s.svc.cluster.local:8080", ksm.namespace); m[1] != want {
		t.Errorf("Prometheus scrapes %s, but the release runs in %s (want target %s)", m[1], ksm.namespace, want)
	}
}

func TestUsageKubeStateMetricsIsInstalledBeforePrometheusScrapesIt(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	ksm, okK := pos["kube-state-metrics"]
	prom, okP := pos["prometheus"]
	if !okK || !okP || ksm >= prom {
		t.Error("kube-state-metrics must be listed before prometheus so the first scrape finds it")
	}
}
