// Local dev's Traefik static configuration (entryPoints, the dynamic file
// provider, and OTel export) now lives in a file instead of Procfile CLI
// flags, because tracing/metrics are static configuration and the file
// provider (deploy/dev/traefik/local/*.yml) only ever carries dynamic
// configuration (docs/design/observability-design.md, 7章).
package traefik

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// Only the fields these tests assert on; local/traefik-static.yml may carry
// more (e.g. api/dashboard flags for local debugging).
type localStaticConfig struct {
	EntryPoints map[string]struct {
		Address string `yaml:"address"`
	} `yaml:"entryPoints"`
	Providers struct {
		File struct {
			Directory string `yaml:"directory"`
		} `yaml:"file"`
	} `yaml:"providers"`
	Tracing *struct {
		OTLP *struct {
			GRPC *struct {
				Endpoint string `yaml:"endpoint"`
				Insecure bool   `yaml:"insecure"`
			} `yaml:"grpc"`
		} `yaml:"otlp"`
	} `yaml:"tracing"`
	Metrics *struct {
		Prometheus *struct {
			EntryPoint        string `yaml:"entryPoint"`
			AddServicesLabels bool   `yaml:"addServicesLabels"`
		} `yaml:"prometheus"`
		OTLP *struct {
			GRPC *struct {
				Endpoint string `yaml:"endpoint"`
				Insecure bool   `yaml:"insecure"`
			} `yaml:"grpc"`
		} `yaml:"otlp"`
	} `yaml:"metrics"`
}

func loadLocalStaticConfig(t *testing.T) localStaticConfig {
	t.Helper()
	data, err := os.ReadFile("../../../dev/traefik/local/traefik-static.yml")
	if err != nil {
		t.Fatalf("read local/traefik-static.yml: %v", err)
	}
	var cfg localStaticConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal local/traefik-static.yml: %v", err)
	}
	return cfg
}

// TestLocalStaticConfig_EntryPointsMatchDocumentedPorts guards README.md's
// documented ports (":8000 public + :8001 internal") now that they're
// defined here instead of Procfile's --entrypoints.*.address flags.
func TestLocalStaticConfig_EntryPointsMatchDocumentedPorts(t *testing.T) {
	cfg := loadLocalStaticConfig(t)
	want := map[string]string{"web": ":8000", "internal": ":8001"}
	for name, addr := range want {
		ep, ok := cfg.EntryPoints[name]
		if !ok {
			t.Fatalf("entryPoints is missing %q", name)
			continue
		}
		if ep.Address != addr {
			t.Errorf("entryPoints[%q].address = %q, want %q", name, ep.Address, addr)
		}
	}
}

// TestLocalStaticConfig_FileProviderStillServesDynamicConfigDir guards that
// consolidating static config into this file didn't drop the dynamic file
// provider that routers.yml/middlewares.yml/etc. depend on.
func TestLocalStaticConfig_FileProviderStillServesDynamicConfigDir(t *testing.T) {
	cfg := loadLocalStaticConfig(t)
	const want = "deploy/dev/traefik/local"
	if cfg.Providers.File.Directory != want {
		t.Errorf("providers.file.directory = %q, want %q", cfg.Providers.File.Directory, want)
	}
}

// TestLocalStaticConfig_TracingAndMetricsExportOTLPOverGRPC guards design
// doc 7章's requirement that both tracing and metrics reach the local OTel
// Collector over insecure (no-TLS) OTLP/gRPC, matching every other service's
// local dev OTEL_EXPORTER_OTLP_ENDPOINT.
func TestLocalStaticConfig_TracingAndMetricsExportOTLPOverGRPC(t *testing.T) {
	cfg := loadLocalStaticConfig(t)
	const wantEndpoint = "127.0.0.1:4317"

	if cfg.Tracing == nil || cfg.Tracing.OTLP == nil || cfg.Tracing.OTLP.GRPC == nil {
		t.Fatal("tracing.otlp.grpc block is missing")
	} else {
		if cfg.Tracing.OTLP.GRPC.Endpoint != wantEndpoint {
			t.Errorf("tracing.otlp.grpc.endpoint = %q, want %q", cfg.Tracing.OTLP.GRPC.Endpoint, wantEndpoint)
		}
		if !cfg.Tracing.OTLP.GRPC.Insecure {
			t.Error("tracing.otlp.grpc.insecure = false, want true (no TLS to the local Collector)")
		}
	}

	if cfg.Metrics == nil || cfg.Metrics.OTLP == nil || cfg.Metrics.OTLP.GRPC == nil {
		t.Fatal("metrics.otlp.grpc block is missing")
	} else {
		if cfg.Metrics.OTLP.GRPC.Endpoint != wantEndpoint {
			t.Errorf("metrics.otlp.grpc.endpoint = %q, want %q", cfg.Metrics.OTLP.GRPC.Endpoint, wantEndpoint)
		}
		if !cfg.Metrics.OTLP.GRPC.Insecure {
			t.Error("metrics.otlp.grpc.insecure = false, want true (no TLS to the local Collector)")
		}
	}
}

// TestLocalStaticConfig_ExposesPrometheusMetricsWithServiceLabels guards
// ADR-0071: Flagger's built-in Traefik queries (request-success-rate /
// request-duration) need per-service labels on a Prometheus endpoint, which
// Traefik serves in addition to (not instead of) the OTLP export above. It
// must sit on its own entryPoint so it never shares web/internal's routing.
func TestLocalStaticConfig_ExposesPrometheusMetricsWithServiceLabels(t *testing.T) {
	cfg := loadLocalStaticConfig(t)

	if cfg.Metrics == nil || cfg.Metrics.Prometheus == nil {
		t.Fatal("metrics.prometheus block is missing")
	}
	prom := cfg.Metrics.Prometheus
	if !prom.AddServicesLabels {
		t.Error("metrics.prometheus.addServicesLabels = false, want true")
	}
	ep, ok := cfg.EntryPoints[prom.EntryPoint]
	if !ok || prom.EntryPoint == "web" || prom.EntryPoint == "internal" {
		t.Fatalf("metrics.prometheus.entryPoint = %q, want a dedicated entryPoint", prom.EntryPoint)
	}
	if ep.Address != ":9100" {
		t.Errorf("entryPoints[%q].address = %q, want :9100", prom.EntryPoint, ep.Address)
	}
}
