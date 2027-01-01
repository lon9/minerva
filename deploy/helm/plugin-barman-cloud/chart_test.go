// Package pluginbarmancloudchart guards the production Barman Cloud plugin
// chart (ADR-0118): the upstream chart pinned to the version of versions.env.
// The tests need helm and, for the first run, the cached/reachable cnpg
// repository, because the upstream chart is a dependency (charts/ is not
// committed).
package pluginbarmancloudchart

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
	out := helm(t, append([]string{"template", "plugin-barman-cloud", ".", "--namespace", "cnpg-system", "--include-crds"}, set...)...)
	var objs []object
	for _, doc := range strings.Split(out, "\n---") {
		var o object
		if err := yaml.Unmarshal([]byte(doc), &o); err == nil && o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func kinds(objs []object) map[string]int {
	out := map[string]int{}
	for _, o := range objs {
		out[o.Kind]++
	}
	return out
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
	if len(chart.Dependencies) != 1 || chart.Dependencies[0].Name != "plugin-barman-cloud" {
		t.Fatalf("dependencies = %+v, want the upstream plugin-barman-cloud chart only", chart.Dependencies)
	}
	if got, want := chart.Dependencies[0].Version, versionsEnv(t, "BARMAN_PLUGIN_CHART_VERSION"); got != want {
		t.Errorf("upstream version = %s, want %s (deploy/dev/cluster/versions.env BARMAN_PLUGIN_CHART_VERSION)", got, want)
	}
}

// The operator and the plugin talk over mTLS with cert-manager-issued
// certificates; without them the plugin never registers and a Cluster that
// names it cannot archive WAL.
func TestIssuesTheMutualTLSCertificatesThroughCertManager(t *testing.T) {
	// Arrange / Act
	got := kinds(render(t))

	// Assert
	if got["Certificate"] != 2 || got["Issuer"] < 1 {
		t.Errorf("kinds = %v, want a client and a server Certificate and an Issuer", got)
	}
}

func TestInstallsTheObjectStoreCRD(t *testing.T) {
	// Arrange / Act
	var found bool
	for _, o := range render(t) {
		if o.Kind == "CustomResourceDefinition" && o.Metadata.Name == "objectstores.barmancloud.cnpg.io" {
			found = true
		}
	}

	// Assert
	if !found {
		t.Error("CRD objectstores.barmancloud.cnpg.io not installed; the Orchestrator creates one per Namespace")
	}
}

func TestPluginRunsNonRootWithReadOnlyRootFilesystemAndBoundedMemory(t *testing.T) {
	// Arrange / Act
	var dep object
	for _, o := range render(t) {
		if o.Kind == "Deployment" {
			dep = o
		}
	}
	spec := dep.Spec.Template.Spec

	// Assert
	if len(spec.Containers) == 0 {
		t.Fatal("no Deployment rendered")
	}
	c := spec.Containers[0]
	if dep.Metadata.Namespace != "cnpg-system" {
		t.Errorf("namespace = %q, want cnpg-system (next to the operator)", dep.Metadata.Namespace)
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
		t.Errorf("resources = %+v, want cpu/memory requests and a memory limit", c.Resources)
	}
}
