// Package otelcollectorchart holds the Helm chart for the OTel Collector's
// production Deployment/Service (docs/todo/observability-implementation-todo.md
// Phase 8; ADR-0039: central Deployment, not a DaemonSet, 2 replicas) and a
// test that guards its replica count, exporter wiring to Jaeger (ADR-0040),
// and security posture.
package otelcollectorchart

import (
	"bytes"
	"os/exec"
	"testing"

	"gopkg.in/yaml.v3"
)

type resourceList struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

type resourceRequirements struct {
	Requests resourceList `yaml:"requests"`
	Limits   resourceList `yaml:"limits"`
}

type container struct {
	Name            string               `yaml:"name"`
	Image           string               `yaml:"image"`
	Resources       resourceRequirements `yaml:"resources"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
	} `yaml:"securityContext"`
}

type deployment struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec struct {
				SecurityContext struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []container `yaml:"containers"`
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

type configMap struct {
	Kind string `yaml:"kind"`
	Data struct {
		Config string `yaml:"config.yaml"`
	} `yaml:"data"`
}

// collectorConfig mirrors deploy/dev/compose/otel-collector/config_test.go's shape -
// this chart's rendered config.yaml must be structurally compatible with
// the same OTel Collector so dev/prod pipelines are comparable.
type collectorConfig struct {
	Exporters map[string]struct {
		Endpoint string `yaml:"endpoint"`
	} `yaml:"exporters"`
	Service struct {
		Pipelines map[string]struct {
			Receivers  []string `yaml:"receivers"`
			Processors []string `yaml:"processors"`
			Exporters  []string `yaml:"exporters"`
		} `yaml:"pipelines"`
	} `yaml:"service"`
}

func renderTemplate(t *testing.T, extraSetArgs ...string) string {
	t.Helper()
	args := append([]string{"template", "otel-collector", "."}, extraSetArgs...)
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

func renderDeployment(t *testing.T, extraSetArgs ...string) deployment {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != "Deployment" {
			continue
		}
		var d deployment
		if err := yaml.Unmarshal(doc, &d); err != nil {
			t.Fatalf("unmarshal Deployment manifest: %v\nmanifest:\n%s", err, doc)
		}
		return d
	}
	t.Fatal("no Deployment found in rendered chart")
	return deployment{}
}

func renderService(t *testing.T, extraSetArgs ...string) service {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != "Service" {
			continue
		}
		var s service
		if err := yaml.Unmarshal(doc, &s); err != nil {
			t.Fatalf("unmarshal Service manifest: %v\nmanifest:\n%s", err, doc)
		}
		return s
	}
	t.Fatal("no Service found in rendered chart")
	return service{}
}

func renderCollectorConfig(t *testing.T, extraSetArgs ...string) collectorConfig {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplate(t, extraSetArgs...)), []byte("\n---\n")) {
		if kindOf(doc) != "ConfigMap" {
			continue
		}
		var cm configMap
		if err := yaml.Unmarshal(doc, &cm); err != nil {
			t.Fatalf("unmarshal ConfigMap manifest: %v\nmanifest:\n%s", err, doc)
		}
		var cfg collectorConfig
		if err := yaml.Unmarshal([]byte(cm.Data.Config), &cfg); err != nil {
			t.Fatalf("unmarshal embedded config.yaml: %v\nconfig.yaml:\n%s", err, cm.Data.Config)
		}
		return cfg
	}
	t.Fatal("no ConfigMap found in rendered chart")
	return collectorConfig{}
}

// TestOtelCollectorChart_DefaultsToTwoReplicas guards ADR-0039's Decision:
// a central Deployment (not a DaemonSet) with a minimum of 2 replicas so
// the Collector isn't a single point of failure, independent of cluster
// node count.
func TestOtelCollectorChart_DefaultsToTwoReplicas(t *testing.T) {
	d := renderDeployment(t)
	if d.Spec.Replicas != 2 {
		t.Fatalf("spec.replicas = %d, want 2 (ADR-0039)", d.Spec.Replicas)
	}
}

// TestOtelCollectorChart_ContainerUsesConfiguredImage guards basic
// templating correctness: the image repository/tag must come from values.
func TestOtelCollectorChart_ContainerUsesConfiguredImage(t *testing.T) {
	d := renderDeployment(t, "--set=image.repository=example.com/otelcol", "--set=image.tag=v1.2.3")
	containers := d.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("len(containers) = %d, want 1", len(containers))
	}
	if want := "example.com/otelcol:v1.2.3"; containers[0].Image != want {
		t.Fatalf("image = %q, want %q", containers[0].Image, want)
	}
}

// TestOtelCollectorChart_ExportsTracesToConfiguredJaegerEndpointOverInsecureOTLP
// guards ADR-0040 (Jaeger accepts OTLP directly) and this chart's own
// values-driven wiring: the rendered config.yaml must point its traces
// exporter at values.jaeger.endpoint, not a hardcoded local-dev hostname
// (deploy/dev/compose/otel-collector/local-config.yaml's "jaeger:4317" only resolves
// inside docker-compose's network).
func TestOtelCollectorChart_ExportsTracesToConfiguredJaegerEndpointOverInsecureOTLP(t *testing.T) {
	cfg := renderCollectorConfig(t, "--set=jaeger.endpoint=jaeger.observability.svc.cluster.local:4317")
	exp, ok := cfg.Exporters["otlp/jaeger"]
	if !ok {
		t.Fatal(`exporters is missing "otlp/jaeger"`)
	}
	if want := "jaeger.observability.svc.cluster.local:4317"; exp.Endpoint != want {
		t.Errorf(`exporters["otlp/jaeger"].endpoint = %q, want %q`, exp.Endpoint, want)
	}
	traces, ok := cfg.Service.Pipelines["traces"]
	if !ok {
		t.Fatal(`service.pipelines is missing "traces"`)
	}
	found := false
	for _, e := range traces.Exporters {
		if e == "otlp/jaeger" {
			found = true
		}
	}
	if !found {
		t.Errorf("service.pipelines.traces.exporters = %v, want to include %q", traces.Exporters, "otlp/jaeger")
	}
}

// TestOtelCollectorChart_OmitsDebugExporter guards against accidentally
// carrying local dev's verbose debug exporter
// (deploy/dev/compose/otel-collector/local-config.yaml) into production, which would
// spend CPU/log volume on every span for no operational benefit there.
func TestOtelCollectorChart_OmitsDebugExporter(t *testing.T) {
	cfg := renderCollectorConfig(t)
	if _, ok := cfg.Exporters["debug"]; ok {
		t.Error(`exporters includes "debug", want it omitted in the production chart`)
	}
}

// TestOtelCollectorChart_RunsAsNonRoot guards this repo's general
// defense-in-depth posture (mirrored from the web-console/nodeagent
// charts).
func TestOtelCollectorChart_RunsAsNonRoot(t *testing.T) {
	d := renderDeployment(t)
	podSC := d.Spec.Template.Spec.SecurityContext
	if podSC.RunAsNonRoot == nil || !*podSC.RunAsNonRoot {
		t.Fatal("pod securityContext.runAsNonRoot is not true")
	}
	containerSC := d.Spec.Template.Spec.Containers[0].SecurityContext
	if containerSC.AllowPrivilegeEscalation == nil || *containerSC.AllowPrivilegeEscalation {
		t.Fatal("container securityContext.allowPrivilegeEscalation is not false")
	}
}

// TestOtelCollectorChart_SetsResourceRequestsAndLimits guards the
// 2026-09-09 resource-minimization architecture decision: every container
// must declare both requests and limits, never left unbounded.
func TestOtelCollectorChart_SetsResourceRequestsAndLimits(t *testing.T) {
	d := renderDeployment(t)
	res := d.Spec.Template.Spec.Containers[0].Resources
	if res.Requests.CPU == "" || res.Requests.Memory == "" {
		t.Fatalf("resources.requests not set: %+v", res.Requests)
	}
	if res.Limits.CPU == "" || res.Limits.Memory == "" {
		t.Fatalf("resources.limits not set: %+v", res.Limits)
	}
}

// TestOtelCollectorChart_ServiceSelectsDeploymentPodsAtDocumentedDNSName
// guards both that the Service routes to this Deployment's pods, and that
// its name matches the DNS name ADR-0039's Decision names explicitly
// (`otel-collector.<namespace>.svc.cluster.local:4317`) - every minerva
// service's OTEL_EXPORTER_OTLP_ENDPOINT in production depends on this name.
func TestOtelCollectorChart_ServiceSelectsDeploymentPodsAtDocumentedDNSName(t *testing.T) {
	d := renderDeployment(t)
	s := renderService(t)

	if want := "otel-collector"; s.Metadata.Name != want {
		t.Fatalf("service name = %q, want %q (ADR-0039)", s.Metadata.Name, want)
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
	wantPorts := map[int]bool{4317: false, 4318: false}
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
