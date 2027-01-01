package stackvalues

// Invariants of the tracing releases (jaeger, otel-collector;
// docs/todo/kind-stack-observability-implementation-todo.md): every service exports OTLP
// traces to the one Collector, which forwards them to Jaeger. A drifted address does not
// fail anything (telemetry is best effort), traces just never show up, so the wiring is
// pinned here.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const tracingNamespace = "monitoring"

func chartDefaults(t *testing.T, chart string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(helmChartsDir, chart, "values.yaml"))
	if os.IsNotExist(err) {
		return nil // a chart without defaults (paas-crds) takes no otlpEndpoint
	}
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s values.yaml: %v", chart, err)
	}
	return v
}

func asInt(v any) int {
	n, _ := v.(int)
	return n
}

// otlpExporters are the releases whose chart takes an otlpEndpoint value.
func otlpExporters(t *testing.T) []release {
	t.Helper()
	var out []release
	for _, r := range loadReleases(t) {
		if _, ok := chartDefaults(t, r.chart)["otlpEndpoint"]; ok {
			out = append(out, r)
		}
	}
	return out
}

func TestTracingReleasesAreListedInTheirNamespace(t *testing.T) {
	for _, name := range []string{"jaeger", "otel-collector"} {
		r, _ := execRelease(t, name)
		if r.chart != name || r.namespace != tracingNamespace {
			t.Errorf("%s: chart %q namespace %q, want chart %q namespace %q", name, r.chart, r.namespace, name, tracingNamespace)
		}
	}
}

func TestTracingInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	if pos["jaeger"] >= pos["otel-collector"] {
		t.Error("jaeger must be installed before otel-collector (the Collector's exporter dials it)")
	}
	exporters := otlpExporters(t)
	if len(exporters) == 0 {
		t.Fatal("no chart takes an otlpEndpoint value")
	}
	for _, r := range exporters {
		if pos["otel-collector"] >= pos[r.name] {
			t.Errorf("otel-collector must be installed before %s, which exports traces to it", r.name)
		}
	}
}

// stackOTLPEndpoint reads the OTLP_ENDPOINT stack.sh passes to every exporting release.
func stackOTLPEndpoint(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^OTLP_ENDPOINT=(\S+)\s*$`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("stack.sh does not define OTLP_ENDPOINT")
	}
	return strings.Trim(m[1], `"'`)
}

func TestExportersPointAtTheCollectorService(t *testing.T) {
	svc, _ := chartDefaults(t, "otel-collector")["service"].(map[string]any)
	want := fmt.Sprintf("http://%v.%s.svc.cluster.local:%d", svc["name"], tracingNamespace, asInt(svc["otlpGrpcPort"]))
	if got := stackOTLPEndpoint(t); got != want {
		t.Errorf("stack.sh OTLP_ENDPOINT = %q, want %q (the otel-collector Service)", got, want)
	}
}

// The otlpEndpoint has to reach every chart that takes it, from one place.
func TestStackShPassesOTLPEndpointToExporters(t *testing.T) {
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`--set-string\s+"?otlpEndpoint=\$\{?OTLP_ENDPOINT\}?`).Match(raw) {
		t.Error("stack.sh never passes --set-string otlpEndpoint=$OTLP_ENDPOINT to helm")
	}
	for _, r := range otlpExporters(t) {
		if v := lookup(loadValues(t, r), "otlpEndpoint"); v != "" {
			t.Errorf("%s.yaml sets otlpEndpoint %q; stack.sh owns it so the address lives in one place", r.name, v)
		}
	}
}

func TestCollectorForwardsToTheJaegerService(t *testing.T) {
	svc, _ := chartDefaults(t, "jaeger")["service"].(map[string]any)
	port := asInt(svc["otlpGrpcPort"])
	short := fmt.Sprintf("%v:%d", svc["name"], port)
	full := fmt.Sprintf("%v.%s.svc.cluster.local:%d", svc["name"], tracingNamespace, port)

	cr, _ := execRelease(t, "otel-collector")
	got := lookup(loadValues(t, cr), "jaeger.endpoint")
	if got == "" {
		got = lookup(chartDefaults(t, "otel-collector"), "jaeger.endpoint")
	}
	if got != short && got != full {
		t.Errorf("otel-collector forwards to %q, want the jaeger Service (%q or %q)", got, short, full)
	}
}

// Kind has one node and a small budget: a single Collector replica.
func TestTracingFitsKind(t *testing.T) {
	cr, _ := execRelease(t, "otel-collector")
	if n := asInt(loadValues(t, cr)["replicaCount"]); n != 1 {
		t.Errorf("otel-collector replicaCount = %d on kind, want 1", n)
	}
}

// Traefik is the edge of every trace. Its chart has no otlpEndpoint value (tracing is
// static configuration of the upstream subchart), so traefik.yaml points it at the
// Collector's gRPC port itself; the address is host:port, without a scheme.
func TestTraefikExportsTracesToTheCollector(t *testing.T) {
	svc, _ := chartDefaults(t, "otel-collector")["service"].(map[string]any)
	want := fmt.Sprintf("%v.%s.svc.cluster.local:%d", svc["name"], tracingNamespace, asInt(svc["otlpGrpcPort"]))

	_, v := execRelease(t, "traefik")
	if got := lookupAny(v, "traefik.tracing.otlp.enabled"); got != true {
		t.Errorf("traefik.tracing.otlp.enabled = %v, want true", got)
	}
	if got := lookupAny(v, "traefik.tracing.otlp.grpc.enabled"); got != true {
		t.Errorf("traefik.tracing.otlp.grpc.enabled = %v, want true", got)
	}
	if got := lookup(v, "traefik.tracing.otlp.grpc.endpoint"); got != want {
		t.Errorf("traefik.tracing.otlp.grpc.endpoint = %q, want %q", got, want)
	}
	if got := lookupAny(v, "traefik.tracing.otlp.grpc.insecure"); got != true {
		t.Errorf("traefik.tracing.otlp.grpc.insecure = %v, want true (no TLS to the Collector)", got)
	}
}
