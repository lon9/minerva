package otelcollector

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeService struct {
	Image    string   `yaml:"image"`
	Profiles []string `yaml:"profiles"`
	Ports    []string `yaml:"ports"`
	Volumes  []string `yaml:"volumes"`
}

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

func loadRootCompose(t *testing.T) composeFile {
	t.Helper()
	data, err := os.ReadFile("../../../../docker-compose.yml")
	if err != nil {
		t.Fatalf("read docker-compose.yml: %v", err)
	}
	var cfg composeFile
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal docker-compose.yml: %v", err)
	}
	return cfg
}

// TestComposeObservabilityProfile_OTelCollectorPublishesDocumentedOTLPPorts
// guards that otel-collector's host-published OTLP ports match what every
// minerva service's OTEL_EXPORTER_OTLP_ENDPOINT and
// deploy/dev/traefik/local/traefik-static.yml already hardcode (127.0.0.1:4317)
// - a port drift here would silently break tracing for everyone even though
// the Collector container itself starts fine. Also guards that the service
// stays behind the `observability` profile (design doc 12章: off by default,
// so `make dev-up`'s speed/resource usage doesn't change for people who
// never opt in).
func TestComposeObservabilityProfile_OTelCollectorPublishesDocumentedOTLPPorts(t *testing.T) {
	cfg := loadRootCompose(t)
	svc, ok := cfg.Services["otel-collector"]
	if !ok {
		t.Fatal("docker-compose.yml is missing the otel-collector service")
	}
	if !containsStr(svc.Profiles, "observability") {
		t.Errorf("otel-collector.profiles = %v, want to include %q", svc.Profiles, "observability")
	}
	for _, want := range []string{"4317:4317", "4318:4318"} {
		if !containsStr(svc.Ports, want) {
			t.Errorf("otel-collector.ports = %v, want to include %q", svc.Ports, want)
		}
	}
}

// TestComposeObservabilityProfile_OTelCollectorMountsLocalConfig guards that
// the Collector container actually loads
// deploy/dev/compose/otel-collector/local-config.yaml, rather than silently falling back
// to its image's built-in default config (which wouldn't know about Jaeger).
func TestComposeObservabilityProfile_OTelCollectorMountsLocalConfig(t *testing.T) {
	cfg := loadRootCompose(t)
	svc, ok := cfg.Services["otel-collector"]
	if !ok {
		t.Fatal("docker-compose.yml is missing the otel-collector service")
	}
	const want = "./deploy/dev/compose/otel-collector/local-config.yaml:/etc/otelcol-contrib/config.yaml:ro"
	if !containsStr(svc.Volumes, want) {
		t.Errorf("otel-collector.volumes = %v, want to include %q", svc.Volumes, want)
	}
}

// TestComposeObservabilityProfile_JaegerUIIsReachableAndOptIn guards
// Jaeger's documented UI port (design doc 12章) and that it stays behind the
// same opt-in profile as otel-collector.
func TestComposeObservabilityProfile_JaegerUIIsReachableAndOptIn(t *testing.T) {
	cfg := loadRootCompose(t)
	svc, ok := cfg.Services["jaeger"]
	if !ok {
		t.Fatal("docker-compose.yml is missing the jaeger service")
	}
	if !containsStr(svc.Profiles, "observability") {
		t.Errorf("jaeger.profiles = %v, want to include %q", svc.Profiles, "observability")
	}
	if !containsStr(svc.Ports, "16686:16686") {
		t.Errorf("jaeger.ports = %v, want to include %q", svc.Ports, "16686:16686")
	}
}
