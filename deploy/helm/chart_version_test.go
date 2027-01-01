package helm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// upstreamVersioned are the charts whose appVersion names the third-party software they install. Every
// other chart's is the release's own (ADR-0185).
var upstreamVersioned = []string{
	"clickhouse", "cloudnative-pg", "flagger", "hydra", "kube-state-metrics", "nats", "plugin-barman-cloud",
	"postgres", "registry-cache", "seaweedfs", "traefik", "valkey", "zot",
}

// A release has one version: a chart left behind would name a combination nobody tested.
func TestEveryChartHasTheReleaseVersion(t *testing.T) {
	files, err := filepath.Glob("*/Chart.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no charts: %v", err)
	}
	release := ""
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var chart struct {
			Version    string `yaml:"version"`
			AppVersion string `yaml:"appVersion"`
		}
		if err := yaml.Unmarshal(raw, &chart); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if release == "" {
			release = chart.Version
		}
		if chart.Version == "" || chart.Version != release {
			t.Errorf("%s: version %q, want %q as in %s", file, chart.Version, release, files[0])
		}
		if !slices.Contains(upstreamVersioned, filepath.Dir(file)) && chart.AppVersion != release {
			t.Errorf("%s: appVersion %q, want the release's %q", file, chart.AppVersion, release)
		}
	}
}
