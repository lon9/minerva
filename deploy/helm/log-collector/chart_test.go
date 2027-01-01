// Package logcollectorchart guards the Fluent Bit DaemonSet that ships tenant
// workload logs to VictoriaLogs (ADR-0079, spike 15): only env-* namespaces
// are tailed, lines are cut at 16 KiB, and each workload is rate limited.
package logcollectorchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type manifest struct {
	Kind string `yaml:"kind"`
	Meta struct {
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Template struct {
			Meta struct {
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
			Spec struct {
				Containers []struct {
					Image           string `yaml:"image"`
					SecurityContext struct {
						ReadOnlyRootFilesystem *bool `yaml:"readOnlyRootFilesystem"`
					} `yaml:"securityContext"`
					VolumeMounts []struct {
						MountPath string `yaml:"mountPath"`
						ReadOnly  bool   `yaml:"readOnly"`
					} `yaml:"volumeMounts"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func render(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("helm", append([]string{"template", "log-collector", "."}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

func renderOne(t *testing.T, kind string, args ...string) manifest {
	t.Helper()
	out, err := render(t, append([]string{"--set=image.tag=v0-test"}, args...)...)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, doc := range strings.Split(out, "\n---\n") {
		var m manifest
		if err := yaml.Unmarshal([]byte(doc), &m); err == nil && m.Kind == kind {
			return m
		}
	}
	t.Fatalf("no %s in rendered chart", kind)
	return manifest{}
}

func TestChart_RefusesToRenderWithoutAnImageTag(t *testing.T) {
	out, err := render(t)
	if err == nil || !strings.Contains(out, "image.tag") {
		t.Fatalf("want a required image.tag failure, err=%v\n%s", err, out)
	}
}

func TestConfig_TailsOnlyTenantEnvironmentNamespaces(t *testing.T) {
	cm := renderOne(t, "ConfigMap")

	if !strings.Contains(cm.Data["fluent-bit.yaml"], "/var/log/containers/*_env-*_*.log") {
		t.Errorf("tail path must be limited to env-* namespaces:\n%s", cm.Data["fluent-bit.yaml"])
	}
}

func TestConfig_CutsLongLinesAndRateLimitsPerWorkload(t *testing.T) {
	cm := renderOne(t, "ConfigMap")
	lua := cm.Data["guard.lua"]

	for _, want := range []string{"16384", "paas.dev/workload-id", "dropped_before", "500", "100"} {
		if !strings.Contains(lua, want) {
			t.Errorf("guard.lua missing %q:\n%s", want, lua)
		}
	}
}

func TestConfig_ShipsToVictoriaLogsJSONLine(t *testing.T) {
	cm := renderOne(t, "ConfigMap")
	cfg := cm.Data["fluent-bit.yaml"]

	for _, want := range []string{"victorialogs", "/insert/jsonline", "_stream_fields"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("fluent-bit.yaml missing %q:\n%s", want, cfg)
		}
	}
}

// The kubernetes filter reads each Pod's whole API object, 32 KB at most by
// default. A Database Pod exceeds that, and its lines were then stored without
// a namespace, Pod or workload, where no workload query finds them.
func TestConfig_ReadsMetadataOfPodsLargerThanTheDefaultBuffer(t *testing.T) {
	cm := renderOne(t, "ConfigMap")
	var cfg struct {
		Pipeline struct {
			Filters []map[string]any `yaml:"filters"`
		} `yaml:"pipeline"`
	}
	if err := yaml.Unmarshal([]byte(cm.Data["fluent-bit.yaml"]), &cfg); err != nil {
		t.Fatalf("parse fluent-bit.yaml: %v", err)
	}

	for _, f := range cfg.Pipeline.Filters {
		if f["name"] == "kubernetes" {
			if got := f["buffer_size"]; got != "2M" {
				t.Errorf("kubernetes filter buffer_size = %v, want 2M", got)
			}
			return
		}
	}
	t.Fatal("no kubernetes filter")
}

// workloadobs queries VictoriaLogs by these flat field names (services/
// workloadobs logFilter); Fluent Bit's kubernetes filter nests them under
// kubernetes.*, so guard.lua must flatten them and the stream fields must use
// the flat names. A mismatch makes every workload's logs read back empty.
func TestConfig_EmitsTheFieldNamesWorkloadobsQueries(t *testing.T) {
	cm := renderOne(t, "ConfigMap")
	lua := cm.Data["guard.lua"]

	for _, want := range []string{
		`record["namespace"]`, `record["pod"]`, `record["container"]`,
		`record["workload_kind"]`, `record["workload_id"]`, "paas.dev/workload-kind",
	} {
		if !strings.Contains(lua, want) {
			t.Errorf("guard.lua must set %s:\n%s", want, lua)
		}
	}
	if !strings.Contains(cm.Data["fluent-bit.yaml"], "_stream_fields=namespace,pod,container&") {
		t.Errorf("stream fields must be the flat names:\n%s", cm.Data["fluent-bit.yaml"])
	}
}

// Fluent Bit reads its config at start, so a ConfigMap change must roll the
// Pods; without the checksum a helm upgrade silently keeps the old pipeline.
func TestDaemonSet_RollsWhenTheConfigChanges(t *testing.T) {
	before := renderOne(t, "DaemonSet").Spec.Template.Meta.Annotations["checksum/config"]
	after := renderOne(t, "DaemonSet", "--set=maxLineBytes=8192").Spec.Template.Meta.Annotations["checksum/config"]

	if before == "" || after == "" || before == after {
		t.Errorf("checksum/config must exist and change with the config: before=%q after=%q", before, after)
	}
}

func TestDaemonSet_MountsHostLogsReadOnlyWithReadOnlyRoot(t *testing.T) {
	ds := renderOne(t, "DaemonSet")
	c := ds.Spec.Template.Spec.Containers[0]

	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("readOnlyRootFilesystem must be true")
	}
	ro := false
	for _, m := range c.VolumeMounts {
		if m.MountPath == "/var/log" && m.ReadOnly {
			ro = true
		}
	}
	if !ro {
		t.Errorf("/var/log must be mounted read-only: %+v", c.VolumeMounts)
	}
}

// The Control Plane cluster runs its own collector (OPS-04): it tails every
// namespace except tenant env-* ones, so a Control Plane release is the same
// chart with a wider glob and an exclusion list.
func TestConfig_ExcludesNamespacesFromTheTail(t *testing.T) {
	cm := renderOne(t, "ConfigMap",
		"--set=namespaceGlob=*",
		"--set=excludeNamespaceGlobs={env-*,kube-system}")
	cfg := cm.Data["fluent-bit.yaml"]

	for _, want := range []string{
		"path: /var/log/containers/*_*_*.log",
		"exclude_path: /var/log/containers/*_env-*_*.log,/var/log/containers/*_kube-system_*.log",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("fluent-bit.yaml missing %q:\n%s", want, cfg)
		}
	}
}

func TestConfig_HasNoExcludePathByDefault(t *testing.T) {
	cm := renderOne(t, "ConfigMap")

	if strings.Contains(cm.Data["fluent-bit.yaml"], "exclude_path") {
		t.Errorf("default must not exclude anything:\n%s", cm.Data["fluent-bit.yaml"])
	}
}

// Two releases can share a cluster (the dev cluster is Control Plane and
// workload cluster at once), so every object name, including the
// cluster-scoped ones, must follow the release name override.
func TestChart_NamesEveryObjectAfterTheNameOverride(t *testing.T) {
	out, err := render(t, "--set=image.tag=v0-test", "--set=name=cp-log-collector")
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "# Source:") {
			continue
		}
		if strings.Contains(strings.ReplaceAll(line, "cp-log-collector", ""), "log-collector") {
			t.Errorf("an object still carries the default name: %q", line)
		}
	}
	if !strings.Contains(out, "name: cp-log-collector-config") {
		t.Errorf("ConfigMap must be cp-log-collector-config:\n%s", out)
	}
}
