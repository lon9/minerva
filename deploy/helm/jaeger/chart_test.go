// Package jaegerchart holds the Helm chart for Jaeger's production
// Deployment/Service/PersistentVolumeClaim (docs/observability-
// implementation-todo.md Phase 8; ADR-0040: Jaeger v2, Badger storage,
// single process) and a test that guards its persistence wiring and
// deliberately fixed single-replica posture.
package jaegerchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/resource"
)

type resourceList struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

type resourceRequirements struct {
	Requests resourceList `yaml:"requests"`
	Limits   resourceList `yaml:"limits"`
}

type volumeMount struct {
	Name      string `yaml:"name"`
	MountPath string `yaml:"mountPath"`
}

type envVar struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

type container struct {
	Name            string               `yaml:"name"`
	Image           string               `yaml:"image"`
	Args            []string             `yaml:"args"`
	Env             []envVar             `yaml:"env"`
	Resources       resourceRequirements `yaml:"resources"`
	VolumeMounts    []volumeMount        `yaml:"volumeMounts"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
	} `yaml:"securityContext"`
}

type volume struct {
	Name                  string `yaml:"name"`
	PersistentVolumeClaim *struct {
		ClaimName string `yaml:"claimName"`
	} `yaml:"persistentVolumeClaim"`
}

type deployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Strategy struct {
			Type string `yaml:"type"`
		} `yaml:"strategy"`
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []container `yaml:"containers"`
				Volumes    []volume    `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

type service struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Selector map[string]string `yaml:"selector"`
		Ports    []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

type pvc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		AccessModes []string `yaml:"accessModes"`
		Resources   struct {
			Requests struct {
				Storage string `yaml:"storage"`
			} `yaml:"requests"`
		} `yaml:"resources"`
	} `yaml:"spec"`
}

type configMap struct {
	Kind string `yaml:"kind"`
	Data struct {
		Config string `yaml:"config.yaml"`
	} `yaml:"data"`
}

// jaegerConfig mirrors the Jaeger v2 config schema
// (jaegertracing/jaeger's cmd/jaeger/config-badger.yaml) - a
// jaeger_storage extension backend, wired through jaeger_query and the
// traces pipeline's storage exporter.
type jaegerConfig struct {
	Extensions struct {
		JaegerStorage struct {
			Backends map[string]struct {
				Badger struct {
					Directories struct {
						Keys   string `yaml:"keys"`
						Values string `yaml:"values"`
					} `yaml:"directories"`
					Ephemeral bool `yaml:"ephemeral"`
				} `yaml:"badger"`
			} `yaml:"backends"`
		} `yaml:"jaeger_storage"`
	} `yaml:"extensions"`
	Service struct {
		Pipelines map[string]struct {
			Exporters []string `yaml:"exporters"`
		} `yaml:"pipelines"`
	} `yaml:"service"`
	Exporters map[string]struct {
		TraceStorage string `yaml:"trace_storage"`
	} `yaml:"exporters"`
}

func renderTemplate(t *testing.T, extraSetArgs ...string) string {
	t.Helper()
	args := append([]string{"template", "jaeger", "."}, extraSetArgs...)
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template: %v\nstderr: %s", err, stderr.String())
	}
	return stdout.String()
}

func kindOf(doc []byte) string {
	var probe struct {
		Kind string `yaml:"kind"`
	}
	_ = yaml.Unmarshal(doc, &probe)
	return probe.Kind
}

func renderOne[T any](t *testing.T, kind string, extraSetArgs ...string) T {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != kind {
			continue
		}
		var v T
		if err := yaml.Unmarshal(doc, &v); err != nil {
			t.Fatalf("unmarshal %s manifest: %v\nmanifest:\n%s", kind, err, doc)
		}
		return v
	}
	t.Fatalf("no %s found in rendered chart", kind)
	var zero T
	return zero
}

func renderJaegerConfig(t *testing.T, extraSetArgs ...string) jaegerConfig {
	t.Helper()
	cm := renderOne[configMap](t, "ConfigMap", extraSetArgs...)
	var cfg jaegerConfig
	if err := yaml.Unmarshal([]byte(cm.Data.Config), &cfg); err != nil {
		t.Fatalf("unmarshal embedded config.yaml: %v\nconfig.yaml:\n%s", err, cm.Data.Config)
	}
	return cfg
}

// TestJaegerChart_IsFixedAtOneReplicaWithNoValuesKnob guards ADR-0040's
// Negative consequence: Badger is a single-process store closed over one
// instance, not horizontally scalable. A second replica writing to the
// same PVC would corrupt or lock-contend the store rather than scale it,
// so this chart deliberately hardcodes replicas:1 with no values.yaml
// override, unlike every other chart in this repo.
func TestJaegerChart_IsFixedAtOneReplicaWithNoValuesKnob(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", "--set=replicaCount=5")
	if d.Spec.Replicas != 1 {
		t.Fatalf("spec.replicas = %d, want 1 regardless of --set=replicaCount (ADR-0040: Badger doesn't horizontally scale)", d.Spec.Replicas)
	}
}

// TestJaegerChart_ContainerUsesConfiguredImage guards basic templating
// correctness: image repository/tag must come from values.
func TestJaegerChart_ContainerUsesConfiguredImage(t *testing.T) {
	d := renderOne[deployment](t, "Deployment", "--set=image.repository=example.com/jaeger", "--set=image.tag=v9.9.9")
	containers := d.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("len(containers) = %d, want 1", len(containers))
	}
	if want := "example.com/jaeger:v9.9.9"; containers[0].Image != want {
		t.Fatalf("image = %q, want %q", containers[0].Image, want)
	}
}

// TestJaegerChart_UsesBadgerStorageBackedByThePersistentVolume guards
// ADR-0040's Decision (Badger storage) combined with this chart's own
// contribution over Phase 7's local dev setup: the storage directories
// must be non-ephemeral (ephemeral: false) and the container must mount
// the PersistentVolumeClaim this chart creates at that same path, or data
// would silently live only in the container's writable layer and vanish
// on pod restart/reschedule.
func TestJaegerChart_UsesBadgerStorageBackedByThePersistentVolume(t *testing.T) {
	cfg := renderJaegerConfig(t)
	backend, ok := cfg.Extensions.JaegerStorage.Backends["badger_main"]
	if !ok {
		t.Fatal(`extensions.jaeger_storage.backends is missing "badger_main"`)
	}
	if backend.Badger.Ephemeral {
		t.Error("badger_main.badger.ephemeral = true, want false (ADR-0040: persisted, not ephemeral)")
	}
	if backend.Badger.Directories.Values == "" || backend.Badger.Directories.Keys == "" {
		t.Fatalf("badger_main.badger.directories not set: %+v", backend.Badger.Directories)
	}

	d := renderOne[deployment](t, "Deployment")
	p := renderOne[pvc](t, "PersistentVolumeClaim")

	var mountPath string
	var claimVolumeName string
	for _, v := range d.Spec.Template.Spec.Volumes {
		if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == p.Metadata.Name {
			claimVolumeName = v.Name
		}
	}
	if claimVolumeName == "" {
		t.Fatalf("no pod volume references PersistentVolumeClaim %q", p.Metadata.Name)
	}
	for _, vm := range d.Spec.Template.Spec.Containers[0].VolumeMounts {
		if vm.Name == claimVolumeName {
			mountPath = vm.MountPath
		}
	}
	if mountPath == "" {
		t.Fatal("container does not mount the PVC-backed volume")
	}
	if backend.Badger.Directories.Values != mountPath && !hasPrefixDir(backend.Badger.Directories.Values, mountPath) {
		t.Errorf("badger directories.values = %q, want under PVC mountPath %q", backend.Badger.Directories.Values, mountPath)
	}
}

func hasPrefixDir(path, prefix string) bool {
	if len(path) < len(prefix) {
		return false
	}
	return path[:len(prefix)] == prefix
}

// TestJaegerChart_PVCRequestsConfiguredStorageSize guards that the PVC
// size actually comes from values.yaml, not a hardcoded literal that
// values changes wouldn't affect.
func TestJaegerChart_PVCRequestsConfiguredStorageSize(t *testing.T) {
	p := renderOne[pvc](t, "PersistentVolumeClaim", "--set=persistence.size=10Gi")
	if want := "10Gi"; p.Spec.Resources.Requests.Storage != want {
		t.Errorf("pvc storage request = %q, want %q", p.Spec.Resources.Requests.Storage, want)
	}
	found := false
	for _, m := range p.Spec.AccessModes {
		if m == "ReadWriteOnce" {
			found = true
		}
	}
	if !found {
		t.Errorf("pvc accessModes = %v, want to include ReadWriteOnce", p.Spec.AccessModes)
	}
}

// TestJaegerChart_TracesPipelineExportsToBadgerStorage guards that the
// traces pipeline's storage exporter actually targets the badger_main
// backend declared above - a mismatch here would mean spans are received
// but silently dropped instead of persisted.
func TestJaegerChart_TracesPipelineExportsToBadgerStorage(t *testing.T) {
	cfg := renderJaegerConfig(t)
	traces, ok := cfg.Service.Pipelines["traces"]
	if !ok {
		t.Fatal(`service.pipelines is missing "traces"`)
	}
	if len(traces.Exporters) == 0 {
		t.Fatal("service.pipelines.traces has no exporters")
	}
	exp, ok := cfg.Exporters[traces.Exporters[0]]
	if !ok {
		t.Fatalf("exporters is missing %q", traces.Exporters[0])
	}
	if exp.TraceStorage != "badger_main" {
		t.Errorf("exporters[%q].trace_storage = %q, want %q", traces.Exporters[0], exp.TraceStorage, "badger_main")
	}
}

// TestJaegerChart_RunsAsNonRoot guards this repo's general
// defense-in-depth posture (mirrored from the other charts).
func TestJaegerChart_RunsAsNonRoot(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	podSC := d.Spec.Template.Spec.SecurityContext
	if podSC.RunAsNonRoot == nil || !*podSC.RunAsNonRoot {
		t.Fatal("pod securityContext.runAsNonRoot is not true")
	}
	containerSC := d.Spec.Template.Spec.Containers[0].SecurityContext
	if containerSC.AllowPrivilegeEscalation == nil || *containerSC.AllowPrivilegeEscalation {
		t.Fatal("container securityContext.allowPrivilegeEscalation is not false")
	}
}

// TestJaegerChart_SetsResourceRequestsAndLimits guards the 2026-09-09
// resource-minimization architecture decision.
func TestJaegerChart_SetsResourceRequestsAndLimits(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	res := d.Spec.Template.Spec.Containers[0].Resources
	if res.Requests.CPU == "" || res.Requests.Memory == "" {
		t.Fatalf("resources.requests not set: %+v", res.Requests)
	}
	if res.Limits.CPU == "" || res.Limits.Memory == "" {
		t.Fatalf("resources.limits not set: %+v", res.Limits)
	}
}

// TestJaegerChart_ServiceExposesOTLPAndUIPortsAndSelectsDeploymentPods
// guards that the Service both routes to this Deployment's pods and
// exposes the ports the Collector chart (OTLP 4317/4318) and operators
// (UI 16686) need.
func TestJaegerChart_ServiceExposesOTLPAndUIPortsAndSelectsDeploymentPods(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	s := renderOne[service](t, "Service")

	if want := "jaeger"; s.Metadata.Name != want {
		t.Fatalf("service name = %q, want %q (otel-collector chart's default jaeger.endpoint depends on this)", s.Metadata.Name, want)
	}
	podLabels := d.Spec.Template.Metadata.Labels
	if len(s.Spec.Selector) == 0 {
		t.Fatal("service has no selector")
	}
	for k, v := range s.Spec.Selector {
		if podLabels[k] != v {
			t.Fatalf("service selector %s=%s does not match pod label %s=%q", k, v, k, podLabels[k])
		}
	}
	wantPorts := map[int]bool{4317: false, 4318: false, 16686: false}
	for _, p := range s.Spec.Ports {
		if _, ok := wantPorts[p.Port]; ok {
			wantPorts[p.Port] = true
		}
	}
	for port, seen := range wantPorts {
		if !seen {
			t.Errorf("service is missing port %d", port)
		}
	}
}

// The data volume is ReadWriteOnce and the store is single-process, so a rolling
// update would start a second instance against the same data and never finish.
func TestJaegerChart_StopsTheOldPodBeforeStartingTheNewOne(t *testing.T) {
	d := renderOne[deployment](t, "Deployment")
	if d.Spec.Strategy.Type != "Recreate" {
		t.Errorf("strategy = %q, want Recreate", d.Spec.Strategy.Type)
	}
}

// Badger's compaction allocates hundreds of MiB of short-lived buffers. Without a
// GOMEMLIMIT below the container limit the Go runtime does not collect them in time
// and the kernel kills the Pod, even with an empty store.
func TestJaegerChart_SetsGoMemoryLimitBelowTheContainerLimit(t *testing.T) {
	c := renderOne[deployment](t, "Deployment").Spec.Template.Spec.Containers[0]

	var goLimit string
	for _, e := range c.Env {
		if e.Name == "GOMEMLIMIT" {
			goLimit = e.Value
		}
	}
	if goLimit == "" {
		t.Fatal("GOMEMLIMIT is not set")
	}
	// Go spells the unit "MiB", Kubernetes "Mi".
	soft, err := resource.ParseQuantity(strings.TrimSuffix(goLimit, "B"))
	if err != nil {
		t.Fatalf("parse GOMEMLIMIT %q: %v", goLimit, err)
	}
	hard, err := resource.ParseQuantity(c.Resources.Limits.Memory)
	if err != nil {
		t.Fatalf("parse memory limit %q: %v", c.Resources.Limits.Memory, err)
	}
	if hard.Cmp(resource.MustParse("1Gi")) < 0 {
		t.Errorf("memory limit = %s, want at least 1Gi", hard.String())
	}
	if soft.Value() > hard.Value()*8/10 {
		t.Errorf("GOMEMLIMIT = %s, want at most 80%% of the memory limit %s", goLimit, hard.String())
	}
}

// A block volume (Longhorn) belongs to root until the kubelet gives it to fsGroup; the image runs as
// 10001 and could not create its directories. local-path hides this: its directories are open to all.
func TestVolumeIsWritableByTheImagesUser(t *testing.T) {
	out, err := exec.Command("helm", "template", "jaeger", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"runAsUser: 10001", "runAsGroup: 10001", "fsGroup: 10001"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the Pod's securityContext has no %q", want)
		}
	}
}
