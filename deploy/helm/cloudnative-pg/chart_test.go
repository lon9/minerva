// Package cloudnativepgchart guards the production CloudNativePG operator chart
// (ADR-0116): the upstream chart pinned to the version of versions.env, with
// the platform's resource and security settings. The tests need helm and, for
// the first run, the cached/reachable cnpg repository, because the upstream
// chart is a dependency (charts/ is not committed).
package cloudnativepgchart

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type object struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Replicas *int `yaml:"replicas"`
		Template struct {
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []struct {
					Resources struct {
						Requests map[string]string `yaml:"requests"`
						Limits   map[string]string `yaml:"limits"`
					} `yaml:"resources"`
					SecurityContext struct {
						AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
						ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
					} `yaml:"securityContext"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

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

func render(t *testing.T, set ...string) []object {
	t.Helper()
	helm(t, "dependency", "build")
	out := helm(t, append([]string{"template", "cloudnative-pg", ".", "--namespace", "cnpg-system", "--include-crds"}, set...)...)
	var objs []object
	for _, doc := range strings.Split(out, "\n---") {
		var o object
		if err := yaml.Unmarshal([]byte(doc), &o); err == nil && o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(t *testing.T, objs []object, kind string) object {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind {
			return o
		}
	}
	t.Fatalf("no %s rendered", kind)
	return object{}
}

func versionsEnv(t *testing.T, key string) string {
	t.Helper()
	raw, err := os.ReadFile("../../dev/cluster/versions.env")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatalf("%s missing from deploy/dev/cluster/versions.env", key)
	return ""
}

// TestUpstreamChartIsPinnedToTheVersionOfTheDevCluster keeps production on the
// operator the dev cluster runs; its versions.env is
// the single source of truth for component versions (ADR-0089).
func TestUpstreamChartIsPinnedToTheVersionOfTheDevCluster(t *testing.T) {
	// Arrange
	raw, err := os.ReadFile("Chart.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var chart struct {
		Dependencies []struct {
			Name    string `yaml:"name"`
			Version string `yaml:"version"`
		} `yaml:"dependencies"`
	}
	if err := yaml.Unmarshal(raw, &chart); err != nil {
		t.Fatal(err)
	}

	// Act / Assert
	if len(chart.Dependencies) != 1 || chart.Dependencies[0].Name != "cloudnative-pg" {
		t.Fatalf("dependencies = %+v, want the upstream cloudnative-pg chart only", chart.Dependencies)
	}
	if got, want := chart.Dependencies[0].Version, versionsEnv(t, "CNPG_CHART_VERSION"); got != want {
		t.Errorf("upstream version = %s, want %s (deploy/dev/cluster/versions.env CNPG_CHART_VERSION)", got, want)
	}
}

func TestOperatorRunsNonRootWithReadOnlyRootFilesystemAndBoundedMemory(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t), "Deployment")
	spec := dep.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if dep.Metadata.Namespace != "cnpg-system" {
		t.Errorf("namespace = %q, want cnpg-system (the Orchestrator's default PLATFORM_DATABASE_OPERATOR_NAMESPACE)", dep.Metadata.Namespace)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
	if c.Resources.Requests["cpu"] == "" || c.Resources.Requests["memory"] == "" || c.Resources.Limits["memory"] == "" {
		t.Errorf("resources = %+v, want cpu/memory requests and a memory limit (the operator caches every Cluster, Pod and Secret it owns)", c.Resources)
	}
}

func TestInstallsTheCRDsTheOrchestratorAndDatabaseAdminUse(t *testing.T) {
	// Arrange / Act
	objs := render(t)

	// Assert
	crds := map[string]bool{}
	for _, o := range objs {
		if o.Kind == "CustomResourceDefinition" {
			crds[o.Metadata.Name] = true
		}
	}
	for _, want := range []string{"clusters.postgresql.cnpg.io", "scheduledbackups.postgresql.cnpg.io", "backups.postgresql.cnpg.io"} {
		if !crds[want] {
			t.Errorf("CRD %s not installed", want)
		}
	}
}

// The platform scrapes with plain Prometheus (deploy/helm/prometheus), not the
// Prometheus Operator, so a PodMonitor would fail to install for lack of its CRD.
func TestDoesNotRenderPodMonitorByDefault(t *testing.T) {
	// Arrange / Act
	objs := render(t)

	// Assert
	for _, o := range objs {
		if o.Kind == "PodMonitor" {
			t.Fatal("PodMonitor rendered; it needs the Prometheus Operator CRDs, which the platform does not install")
		}
	}
}
