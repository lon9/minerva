// Package flaggerchart guards the production Flagger chart (ADR-0071): the
// upstream chart wired to Traefik plus the platform-owned MetricTemplates.
// The tests need helm and, for the first run, the cached/reachable flagger
// repository, because the upstream chart is a dependency (charts/ is not
// committed).
package flaggerchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type metricTemplate struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Provider struct {
			Type    string `yaml:"type"`
			Address string `yaml:"address"`
		} `yaml:"provider"`
		Query string `yaml:"query"`
	} `yaml:"spec"`
}

func helm(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm %s: %v\nstderr: %s", strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String()
}

func render(t *testing.T, set ...string) string {
	t.Helper()
	helm(t, "dependency", "build")
	return helm(t, append([]string{"template", "flagger", "."}, set...)...)
}

func metricTemplates(t *testing.T, set ...string) map[string]metricTemplate {
	t.Helper()
	out := map[string]metricTemplate{}
	for _, doc := range strings.Split(render(t, set...), "\n---\n") {
		var mt metricTemplate
		if err := yaml.Unmarshal([]byte(doc), &mt); err != nil || mt.Kind != "MetricTemplate" {
			continue
		}
		out[mt.Metadata.Name] = mt
	}
	return out
}

// TestFlaggerChart_ConfiguresTraefikProvider guards that Flagger drives
// Canaries through Traefik (the only supported provider) and reads the
// configured Prometheus.
func TestFlaggerChart_ConfiguresTraefikProvider(t *testing.T) {
	manifest := render(t, "--set=flagger.metricsServer=http://prom.example:9090")

	for _, want := range []string{"-mesh-provider=traefik", "-metrics-server=http://prom.example:9090"} {
		if !strings.Contains(manifest, want) {
			t.Errorf("rendered manifest is missing flag %q", want)
		}
	}
}

// TestFlaggerChart_RendersPlatformMetricTemplatesOutsideTenantNamespaces
// guards that both templates the Orchestrator's Canary references exist, in
// the platform namespace, pointing at the configured Prometheus.
func TestFlaggerChart_RendersPlatformMetricTemplatesOutsideTenantNamespaces(t *testing.T) {
	got := metricTemplates(t, "--set=prometheusAddress=http://prom.example:9090")

	for _, name := range []string{"error-rate", "latency-p99"} {
		mt, ok := got[name]
		if !ok {
			t.Fatalf("MetricTemplate %q is not rendered", name)
		}
		if mt.Metadata.Namespace != "flagger-system" {
			t.Errorf("%s namespace = %q, want flagger-system", name, mt.Metadata.Namespace)
		}
		if mt.Spec.Provider.Type != "prometheus" || mt.Spec.Provider.Address != "http://prom.example:9090" {
			t.Errorf("%s provider = %+v, want prometheus at http://prom.example:9090", name, mt.Spec.Provider)
		}
	}
}

// TestFlaggerChart_EmitsFlaggerPlaceholdersVerbatim guards that Helm's own
// templating didn't swallow Flagger's {{ namespace }}/{{ target }}/{{ interval }}.
func TestFlaggerChart_EmitsFlaggerPlaceholdersVerbatim(t *testing.T) {
	got := metricTemplates(t)

	for name, mt := range got {
		for _, ph := range []string{"{{ namespace }}", "{{ target }}", "{{ interval }}"} {
			if !strings.Contains(mt.Spec.Query, ph) {
				t.Errorf("%s query lacks placeholder %s:\n%s", name, ph, mt.Spec.Query)
			}
		}
	}
	if q := got["error-rate"].Spec.Query; !strings.Contains(q, "or vector(0)") {
		t.Errorf("error-rate query must treat an all-5xx canary as 100%% via `or vector(0)`:\n%s", q)
	}
}
