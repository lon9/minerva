// Package otelcollector holds the local dev OTel Collector configuration for
// docker-compose's `observability` profile (docs/design/observability-design.md,
// 12章) and tests guarding both that config and the profile's wiring in the
// root docker-compose.yml. The profile is off by default (only started via
// `docker compose --profile observability up`), so a drift here only breaks
// trace visibility for someone who opted in, but silently - there's no test
// failure or crash to surface it otherwise.
package otelcollector

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

type collectorConfig struct {
	Receivers struct {
		OTLP struct {
			Protocols struct {
				GRPC struct {
					Endpoint string `yaml:"endpoint"`
				} `yaml:"grpc"`
				HTTP struct {
					Endpoint string `yaml:"endpoint"`
				} `yaml:"http"`
			} `yaml:"protocols"`
		} `yaml:"otlp"`
	} `yaml:"receivers"`
	Processors map[string]any `yaml:"processors"`
	Exporters  map[string]struct {
		Endpoint string `yaml:"endpoint"`
		TLS      struct {
			Insecure bool `yaml:"insecure"`
		} `yaml:"tls"`
	} `yaml:"exporters"`
	Service struct {
		Pipelines map[string]struct {
			Receivers  []string `yaml:"receivers"`
			Processors []string `yaml:"processors"`
			Exporters  []string `yaml:"exporters"`
		} `yaml:"pipelines"`
	} `yaml:"service"`
}

func loadLocalConfig(t *testing.T) collectorConfig {
	t.Helper()
	data, err := os.ReadFile("local-config.yaml")
	if err != nil {
		t.Fatalf("read local-config.yaml: %v", err)
	}
	var cfg collectorConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal local-config.yaml: %v", err)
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

// TestLocalConfig_OTLPReceiverListensOnBothProtocols guards that this
// Collector accepts OTLP from every minerva service's Go SDK exporter (gRPC,
// pkg/observability's otlptracegrpc) as well as Traefik's traefik-static.yml,
// which also only speaks OTLP/gRPC - but the http protocol is kept available
// for anything that can't do gRPC (design doc 12章 doesn't restrict to one).
func TestLocalConfig_OTLPReceiverListensOnBothProtocols(t *testing.T) {
	cfg := loadLocalConfig(t)
	if got, want := cfg.Receivers.OTLP.Protocols.GRPC.Endpoint, "0.0.0.0:4317"; got != want {
		t.Errorf("receivers.otlp.protocols.grpc.endpoint = %q, want %q", got, want)
	}
	if got, want := cfg.Receivers.OTLP.Protocols.HTTP.Endpoint, "0.0.0.0:4318"; got != want {
		t.Errorf("receivers.otlp.protocols.http.endpoint = %q, want %q", got, want)
	}
}

// TestLocalConfig_UsesBatchProcessor guards the implementation-todo's
// explicit "batchプロセッサ" requirement (observability-implementation-todo.md
// Phase 7) - without it the Collector would emit one export request per
// span/metric instead of batching them.
func TestLocalConfig_UsesBatchProcessor(t *testing.T) {
	cfg := loadLocalConfig(t)
	if _, ok := cfg.Processors["batch"]; !ok {
		t.Errorf("processors = %v, want to include %q", cfg.Processors, "batch")
	}
}

// TestLocalConfig_TracesExportToJaegerOverInsecureOTLP guards ADR-0040's
// decision that Jaeger v2 accepts OTLP natively - if this ever drifted to a
// deprecated `jaeger` exporter type, the compose profile would silently stop
// forwarding traces since current Collector images no longer ship that
// exporter. TLS must be insecure since Collector and Jaeger only ever talk
// over the compose-internal network, matching every other local OTLP hop
// (Traefik's traefik-static.yml, every service's OTEL_EXPORTER_OTLP_ENDPOINT).
func TestLocalConfig_TracesExportToJaegerOverInsecureOTLP(t *testing.T) {
	cfg := loadLocalConfig(t)
	exp, ok := cfg.Exporters["otlp/jaeger"]
	if !ok {
		t.Fatal(`exporters is missing "otlp/jaeger"`)
	}
	if got, want := exp.Endpoint, "jaeger:4317"; got != want {
		t.Errorf(`exporters["otlp/jaeger"].endpoint = %q, want %q`, got, want)
	}
	if !exp.TLS.Insecure {
		t.Error(`exporters["otlp/jaeger"].tls.insecure = false, want true`)
	}
	if _, ok := cfg.Exporters["debug"]; !ok {
		t.Error(`exporters is missing "debug" (todo list Phase 7: "exporters: jaeger/debug")`)
	}
}

// TestLocalConfig_TracesPipelineWiresReceiverThroughToJaeger guards that the
// receiver/processor/exporter names declared above are actually wired
// together in service.pipelines.traces - declaring a component without
// referencing it from a pipeline is a common Collector config mistake that
// silently drops all data through it.
func TestLocalConfig_TracesPipelineWiresReceiverThroughToJaeger(t *testing.T) {
	cfg := loadLocalConfig(t)
	traces, ok := cfg.Service.Pipelines["traces"]
	if !ok {
		t.Fatal(`service.pipelines is missing "traces"`)
	}
	if !containsStr(traces.Receivers, "otlp") {
		t.Errorf("service.pipelines.traces.receivers = %v, want to include %q", traces.Receivers, "otlp")
	}
	if !containsStr(traces.Processors, "batch") {
		t.Errorf("service.pipelines.traces.processors = %v, want to include %q", traces.Processors, "batch")
	}
	if !containsStr(traces.Exporters, "otlp/jaeger") {
		t.Errorf("service.pipelines.traces.exporters = %v, want to include %q", traces.Exporters, "otlp/jaeger")
	}
}
