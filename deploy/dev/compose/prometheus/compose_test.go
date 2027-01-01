// Package prometheuslocal holds the local dev Prometheus configuration for
// docker-compose's `observability` profile (docs/design/observability-design.md,
// 12章) and tests guarding both that config and the profile's wiring in the
// root docker-compose.yml. The profile is off by default (only started via
// `docker compose --profile observability up`), so a drift here only breaks
// metrics visibility for someone who opted in, but silently - there's no
// test failure or crash to surface it otherwise (mirrors
// deploy/dev/compose/otel-collector/compose_test.go's rationale for the trace side).
package prometheuslocal

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeService struct {
	Image      string   `yaml:"image"`
	Profiles   []string `yaml:"profiles"`
	Ports      []string `yaml:"ports"`
	Volumes    []string `yaml:"volumes"`
	ExtraHosts []string `yaml:"extra_hosts"`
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

func containsStr(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// TestComposeObservabilityProfile_PrometheusPublishesUIPortAndStaysOptIn
// guards Prometheus's documented UI/API port (9090) and that it stays behind
// the same opt-in `observability` profile as otel-collector/jaeger, so
// `make dev-up`'s default speed/resource usage doesn't change for anyone who
// never opts in (mirrors deploy/dev/compose/otel-collector/compose_test.go's jaeger
// test).
func TestComposeObservabilityProfile_PrometheusPublishesUIPortAndStaysOptIn(t *testing.T) {
	cfg := loadRootCompose(t)
	svc, ok := cfg.Services["prometheus"]
	if !ok {
		t.Fatal("docker-compose.yml is missing the prometheus service")
	}
	if !containsStr(svc.Profiles, "observability") {
		t.Errorf("prometheus.profiles = %v, want to include %q", svc.Profiles, "observability")
	}
	if !containsStr(svc.Ports, "9090:9090") {
		t.Errorf("prometheus.ports = %v, want to include %q", svc.Ports, "9090:9090")
	}
}

// TestComposeObservabilityProfile_PrometheusMountsLocalConfig guards that the
// Prometheus container actually loads deploy/dev/compose/prometheus/local-config.yaml,
// rather than silently falling back to its image's built-in empty default
// config (which wouldn't scrape anything).
func TestComposeObservabilityProfile_PrometheusMountsLocalConfig(t *testing.T) {
	cfg := loadRootCompose(t)
	svc, ok := cfg.Services["prometheus"]
	if !ok {
		t.Fatal("docker-compose.yml is missing the prometheus service")
	}
	const want = "./deploy/dev/compose/prometheus/local-config.yaml:/etc/prometheus/prometheus.yml:ro"
	if !containsStr(svc.Volumes, want) {
		t.Errorf("prometheus.volumes = %v, want to include %q", svc.Volumes, want)
	}
}

// TestComposeObservabilityProfile_PrometheusCanReachHostProcesses guards
// that Prometheus can resolve host.docker.internal - minerva's Go services
// run as host processes via the Procfile (goreman/air), not compose
// containers (see docker-compose.yml's header comment), so
// local-config.yaml's scrape targets depend on this mapping existing,
// mirroring hydra's own use of the same extra_hosts entry to reach the host.
func TestComposeObservabilityProfile_PrometheusCanReachHostProcesses(t *testing.T) {
	cfg := loadRootCompose(t)
	svc, ok := cfg.Services["prometheus"]
	if !ok {
		t.Fatal("docker-compose.yml is missing the prometheus service")
	}
	// MINERVA_HOST_IP lets scripts/dev-up.sh point the name at the WSL2 address: on Docker
	// Desktop, host-gateway is the Windows side and refuses connections to WSL2 listeners.
	const want = "host.docker.internal:${MINERVA_HOST_IP:-host-gateway}"
	if !containsStr(svc.ExtraHosts, want) {
		t.Errorf("prometheus.extra_hosts = %v, want to include %q", svc.ExtraHosts, want)
	}
}

// TestDevUpExportsWSLHostIPForPrometheus guards that --observability supplies MINERVA_HOST_IP,
// otherwise the host-gateway fallback silently leaves every scrape target down on WSL2.
func TestDevUpExportsWSLHostIPForPrometheus(t *testing.T) {
	data, err := os.ReadFile("../../../../scripts/dev-up.sh")
	if err != nil {
		t.Fatalf("read scripts/dev-up.sh: %v", err)
	}
	if !strings.Contains(string(data), "export MINERVA_HOST_IP=") {
		t.Error("scripts/dev-up.sh does not export MINERVA_HOST_IP")
	}
}
