// Package helm holds cross-chart checks for deploy/helm.
package helm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// statelessCharts are the Go service charts that share templates/scaling.yaml
// (docs/architecture/scalability-design.md 4.1). Controllers are excluded: they scale by
// leader election, not by load.
var statelessCharts = []string{
	"ai-admin", "secret-admin", "manifest-admin", "audit-admin", "application-webhook", "iam-admin", "metering-admin",
	"config-admin", "organization-admin", "iam-authz", "build-admin", "application-admin",
	"database-admin", "release-admin", "mcp-adapter", "storage-admin", "audit-writer",
	"workloadobs-admin", "notification-admin", "notification-worker", "registry-admin",
	"pubsub-admin", "routing-admin", "kv-admin", "project-admin", "workload-auth",
}

func TestScalingTemplateIsIdenticalAcrossCharts(t *testing.T) {
	ref, err := os.ReadFile(filepath.Join("iam-authz", "templates", "scaling.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range statelessCharts {
		got, err := os.ReadFile(filepath.Join(c, "templates", "scaling.yaml"))
		if err != nil {
			t.Errorf("%s: %v", c, err)
			continue
		}
		want := strings.ReplaceAll(string(ref), "iam-authz", c)
		if string(got) != want {
			t.Errorf("%s: templates/scaling.yaml differs from the shared template", c)
		}
	}
}

func TestDeploymentOmitsReplicasUnderAutoscaling(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	for _, c := range statelessCharts {
		d, err := os.ReadFile(filepath.Join(c, "templates", "deployment.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		s := string(d)
		if !strings.Contains(s, "if not .Values.autoscaling.enabled") {
			t.Errorf("%s: replicas not guarded by autoscaling.enabled", c)
		}
		if !strings.Contains(s, "topologySpreadConstraints:") {
			t.Errorf("%s: no topologySpreadConstraints", c)
		}
		v, _ := os.ReadFile(filepath.Join(c, "values.yaml"))
		for _, k := range []string{"autoscaling:", "podDisruptionBudget:", "topologySpread:"} {
			if !strings.Contains(string(v), "\n"+k) {
				t.Errorf("%s: values.yaml lacks %s", c, k)
			}
		}
	}
}

// TestFunctionAdminAndWebConsoleRenderScalingObjects covers the two charts
// whose scaling.yaml cannot be byte-identical to the shared template (function
// nests its values under admin; web-console names the replica count
// replicaCount).
func TestFunctionAdminAndWebConsoleRenderScalingObjects(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	cases := []struct {
		chart, name string
		set         string
	}{
		{"function", "function-admin", "admin.image.repository=x,admin.image.tag=y,admin.config.iamPlatformAdminAddr=a,admin.config.projectAddr=b,admin.hydra.tokenURL=c,admin.hydra.clientID=d,admin.hydra.clientSecretRef.name=e,admin.hydra.clientSecretRef.key=f,admin.jwt.jwksURL=j,admin.jwt.issuer=i,admin.jwt.audience=a,admin.autoscaling.enabled=true,networkPolicy.traefikNamespace=traefik"},
		{"web-console", "web-console", "config.hydraPublicUrl=a,config.hydraClientId=b,config.redirectUri=c,autoscaling.enabled=true,networkPolicy.traefikNamespace=traefik"},
		{"operator-console", "operator-console", "config.hydraPublicUrl=a,config.hydraClientId=b,config.redirectUri=c,autoscaling.enabled=true"},
	}
	for _, c := range cases {
		out, err := exec.Command("helm", "template", "r", c.chart, "--set", c.set).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", c.chart, err, out)
		}
		s := string(out)
		for _, want := range []string{"kind: HorizontalPodAutoscaler", "kind: PodDisruptionBudget", "topologyKey: kubernetes.io/hostname", "name: " + c.name} {
			if !strings.Contains(s, want) {
				t.Errorf("%s: output lacks %q", c.chart, want)
			}
		}
		if strings.Contains(s, "  replicas:") {
			t.Errorf("%s: Deployment sets replicas under autoscaling", c.chart)
		}
	}
}

// Every scaling.yaml passes autoscaling.extraMetrics through to the HPA, so a cluster that runs a
// metrics adapter (prometheus-adapter, KEDA) can add a per-service metric from values alone.
func TestScalingTemplatesPassExtraMetricsThrough(t *testing.T) {
	for _, c := range append([]string{"function", "web-console"}, statelessCharts...) {
		file := "scaling.yaml"
		if c == "function" {
			file = "admin-scaling.yaml"
		}
		tmpl, err := os.ReadFile(filepath.Join(c, "templates", file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(tmpl), ".extraMetrics") {
			t.Errorf("%s: scaling.yaml ignores autoscaling.extraMetrics", c)
		}
		vals, _ := os.ReadFile(filepath.Join(c, "values.yaml"))
		if !strings.Contains(string(vals), "extraMetrics: []") {
			t.Errorf("%s: values.yaml lacks `extraMetrics: []`", c)
		}
	}
}

// Without the key the scheduler counts the outgoing version's Pods too, and a rolling update leaves
// both new replicas on the node that had none: that node then takes the whole service with it.
func TestTopologySpreadCountsOnlyTheNewVersion(t *testing.T) {
	templates, err := filepath.Glob("*/templates/*.yaml")
	if err != nil || len(templates) == 0 {
		t.Fatalf("no templates (%v)", err)
	}
	seen := 0
	for _, f := range templates {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Count(string(b), "whenUnsatisfiable: ScheduleAnyway")
		seen += want
		if got := strings.Count(string(b), "matchLabelKeys: [pod-template-hash]"); got != want {
			t.Errorf("%s: %d of %d spread constraints have matchLabelKeys", f, got, want)
		}
	}
	if seen == 0 {
		t.Error("no chart spreads its Pods")
	}
}

// The scheduler leaves a node without every topology key out of its scoring. On nodes without a zone
// label a zone constraint therefore switches the spread over nodes off as well.
func TestZonesAreNotSpreadOverUnlessAsked(t *testing.T) {
	templates, err := filepath.Glob("*/templates/*.yaml")
	if err != nil || len(templates) == 0 {
		t.Fatalf("no templates (%v)", err)
	}
	seen := 0
	for _, f := range templates {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if !strings.Contains(l, "topologyKey: topology.kubernetes.io/zone") {
				continue
			}
			seen++
			if i < 2 || !strings.Contains(lines[i-2], "topologySpread.zones }}") {
				t.Errorf("%s:%d: a zone constraint without the zones switch", f, i+1)
			}
		}
		if seen > 0 && strings.Contains(string(b), "topologySpread.zones }}") {
			v, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(f)), "values.yaml"))
			if err != nil || !strings.Contains(string(v), "zones: false") {
				t.Errorf("%s: values.yaml does not leave zones off (%v)", f, err)
			}
		}
	}
	if seen == 0 {
		t.Error("no chart has a zone constraint")
	}
}
