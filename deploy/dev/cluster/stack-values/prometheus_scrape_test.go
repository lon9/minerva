package stackvalues

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// The kind stack runs Cilium, which enforces NetworkPolicy. A release that turns its policy on
// with networkPolicy.traefikNamespace admits Traefik only, so Prometheus's annotated-pods scrape
// times out and ScrapeTargetDown fires for a healthy service (found on the kind stack with
// mcp-adapter). Every such release must also name the Prometheus namespace.
func TestReleasesWithANetworkPolicyAdmitPrometheus(t *testing.T) {
	files, err := filepath.Glob("*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			NetworkPolicy struct {
				TraefikNamespace    string `yaml:"traefikNamespace"`
				PrometheusNamespace string `yaml:"prometheusNamespace"`
			} `yaml:"networkPolicy"`
		}
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if v.NetworkPolicy.TraefikNamespace == "" {
			continue
		}
		// web-console serves static files and exposes no metrics, so Prometheus has nothing to scrape.
		if f == "web-console.yaml" {
			continue
		}
		if v.NetworkPolicy.PrometheusNamespace != "monitoring" {
			t.Errorf("%s: networkPolicy.prometheusNamespace = %q, want monitoring (the policy would block Prometheus's scrape)", f, v.NetworkPolicy.PrometheusNamespace)
		}
	}
}
