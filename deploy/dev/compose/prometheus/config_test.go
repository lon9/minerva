// Package prometheuslocal - see compose_test.go's package doc. This file
// guards deploy/dev/compose/prometheus/local-config.yaml itself: the scrape_configs that
// actually pull each minerva service's /metrics endpoint (Phase 3,
// docs/todo/observability-implementation-todo.md) into the opt-in local
// Prometheus started by docker-compose's `observability` profile.
package prometheuslocal

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

type scrapeConfig struct {
	JobName       string `yaml:"job_name"`
	StaticConfigs []struct {
		Targets []string `yaml:"targets"`
	} `yaml:"static_configs"`
}

type prometheusConfig struct {
	Global struct {
		ScrapeInterval string `yaml:"scrape_interval"`
	} `yaml:"global"`
	ScrapeConfigs []scrapeConfig `yaml:"scrape_configs"`
}

func loadLocalConfig(t *testing.T) prometheusConfig {
	t.Helper()
	data, err := os.ReadFile("local-config.yaml")
	if err != nil {
		t.Fatalf("read local-config.yaml: %v", err)
	}
	var cfg prometheusConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal local-config.yaml: %v", err)
	}
	return cfg
}

func targetOf(t *testing.T, cfg prometheusConfig, job string) string {
	t.Helper()
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName != job {
			continue
		}
		if len(sc.StaticConfigs) == 0 || len(sc.StaticConfigs[0].Targets) == 0 {
			t.Fatalf("scrape_configs[job_name=%q] has no static_configs targets", job)
		}
		return sc.StaticConfigs[0].Targets[0]
	}
	t.Fatalf("scrape_configs is missing job_name %q", job)
	return ""
}

// TestLocalConfig_ScrapesEachServiceAtItsDocumentedHTTPAddrViaHostGateway
// guards that every minerva service exposing a /metrics endpoint (Phase 3:
// iam-authz, iam-admin, project-admin, iam-nodeagent) is actually scraped,
// at the exact host.docker.internal:<port> address matching each service's
// own default *_HTTP_ADDR / MetricsAddr (cmd/*/config.go) - a drift here
// would mean the service silently isn't scraped even though its /metrics
// endpoint works fine standalone.
func TestLocalConfig_ScrapesEachServiceAtItsDocumentedHTTPAddrViaHostGateway(t *testing.T) {
	cfg := loadLocalConfig(t)
	wantTargets := map[string]string{
		"iam-authz":     "host.docker.internal:8080",
		"iam-admin":     "host.docker.internal:8081",
		"project-admin": "host.docker.internal:8082",
		"iam-nodeagent": "host.docker.internal:8085",
		// Traefik's dedicated Prometheus entryPoint (deploy/dev/traefik/local/traefik-static.yml).
		"traefik": "host.docker.internal:9100",
		// Services added after Phase 3; each exposes /metrics on the listener below.
		"application-admin":   "host.docker.internal:8095",
		"application-webhook": "host.docker.internal:8108",
		"audit-admin":         "host.docker.internal:8086",
		"audit-writer":        "host.docker.internal:8087",
		"ai-admin":            "host.docker.internal:8125",
		"build-admin":         "host.docker.internal:8097",
		"config-admin":        "host.docker.internal:8106",
		"database-admin":      "host.docker.internal:8119",
		"function-admin":      "host.docker.internal:8115",
		"mcp-adapter":         "host.docker.internal:8445",
		"metering-admin":      "host.docker.internal:8123",
		"notification-admin":  "host.docker.internal:8089",
		"notification-worker": "host.docker.internal:8090",
		"organization-admin":  "host.docker.internal:8093",
		"pubsub-admin":        "host.docker.internal:8113",
		"registry-admin":      "host.docker.internal:8103",
		"release-admin":       "host.docker.internal:8099",
		"routing-admin":       "host.docker.internal:8111",
		"storage-admin":       "host.docker.internal:8101",
		"workload-auth":       "host.docker.internal:8117",
		"workloadobs-admin":   "host.docker.internal:8109",
	}
	for job, want := range wantTargets {
		if got := targetOf(t, cfg, job); got != want {
			t.Errorf("scrape_configs[job_name=%q] target = %q, want %q", job, got, want)
		}
	}
}

// TestLocalConfig_SetsScrapeInterval guards that global.scrape_interval is
// explicitly set rather than left to Prometheus's own built-in default,
// keeping local dev's cadence a visible, intentional choice.
func TestLocalConfig_SetsScrapeInterval(t *testing.T) {
	cfg := loadLocalConfig(t)
	if cfg.Global.ScrapeInterval == "" {
		t.Error("global.scrape_interval is not set")
	}
}
