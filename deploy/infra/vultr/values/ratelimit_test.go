package values

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helmfile"
)

type sourceCriterion struct {
	RequestHeaderName string `yaml:"requestHeaderName"`
	IPStrategy        *struct {
		Depth int `yaml:"depth"`
	} `yaml:"ipStrategy"`
}

type dynamicConfig struct {
	HTTP struct {
		Routers map[string]struct {
			EntryPoints []string `yaml:"entryPoints"`
			Middlewares []string `yaml:"middlewares"`
		} `yaml:"routers"`
		Middlewares map[string]struct {
			Chain *struct {
				Middlewares []string `yaml:"middlewares"`
			} `yaml:"chain"`
			RateLimit *struct {
				SourceCriterion sourceCriterion `yaml:"sourceCriterion"`
			} `yaml:"rateLimit"`
		} `yaml:"middlewares"`
	} `yaml:"http"`
}

// dynamicFiles parses every file-provider file in the rendered Traefik ConfigMap into one view.
func dynamicFiles(t *testing.T, rendered string) dynamicConfig {
	t.Helper()
	decoder := yaml.NewDecoder(strings.NewReader(rendered))
	var data map[string]string
	for data == nil {
		var object struct {
			Kind     string            `yaml:"kind"`
			Metadata map[string]any    `yaml:"metadata"`
			Data     map[string]string `yaml:"data"`
		}
		if err := decoder.Decode(&object); err != nil {
			t.Fatalf("no dynamic ConfigMap in the render: %v", err)
		}
		if object.Kind == "ConfigMap" && object.Metadata["name"] == "minerva-traefik-dynamic" {
			data = object.Data
		}
	}
	var all dynamicConfig
	for name, content := range data {
		// Decoding into the same value merges the maps of all files, as the file provider does.
		if err := yaml.Unmarshal([]byte(content), &all); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return all
}

// rateLimitsByEntryPoint lists, per entryPoint, the rate limits its routers apply, through chains.
func rateLimitsByEntryPoint(c dynamicConfig) map[string]map[string]sourceCriterion {
	found := map[string]map[string]sourceCriterion{}
	var walk func(entryPoint, name string)
	walk = func(entryPoint, name string) {
		m := c.HTTP.Middlewares[name]
		if m.Chain != nil {
			for _, inner := range m.Chain.Middlewares {
				walk(entryPoint, inner)
			}
		}
		if m.RateLimit != nil {
			if found[entryPoint] == nil {
				found[entryPoint] = map[string]sourceCriterion{}
			}
			found[entryPoint][name] = m.RateLimit.SourceCriterion
		}
	}
	for _, router := range c.HTTP.Routers {
		for _, entryPoint := range router.EntryPoints {
			for _, name := range router.Middlewares {
				walk(entryPoint, name)
			}
		}
	}
	return found
}

func platformTraefik(t *testing.T) helmfile.Release {
	t.Helper()
	releases := releasesOf(t, "releases-platform.tsv")
	i := slices.IndexFunc(releases, func(r helmfile.Release) bool { return r.Name == "traefik" })
	if i < 0 {
		t.Fatal("the Platform installs no traefik")
	}
	return releases[i]
}

// On the Platform, Caddy is the only peer of the web entryPoint. A rate limit that counts the
// connection's address (Traefik's default) would put every client in one bucket, so each one there
// must count the address Caddy appends to X-Forwarded-For (ADR-0145). Direct entryPoints must not:
// a client there writes that header itself.
func TestWebRateLimitsBehindCaddyCountTheClientNotCaddy(t *testing.T) {
	// Arrange
	layers := renderLayers(t)

	// Act
	out, err := template(t, layers, "platform", platformTraefik(t))

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	limits := rateLimitsByEntryPoint(dynamicFiles(t, out))
	if len(limits["web"]) == 0 || len(limits["workload"]) == 0 {
		t.Fatalf("found no rate limit to check: %v", limits)
	}
	for name, criterion := range limits["web"] {
		if criterion.RequestHeaderName != "" {
			continue // counts a header, not an address
		}
		if criterion.IPStrategy == nil || criterion.IPStrategy.Depth != 1 {
			t.Errorf("web: %s counts the peer, which is Caddy", name)
		}
	}
	for name, criterion := range limits["workload"] {
		if criterion.IPStrategy != nil {
			t.Errorf("workload: %s trusts a header its clients write", name)
		}
	}
}

// Without a proxy in front (the chart's default, and Kind), counting X-Forwarded-For would count
// what the client sent.
func TestRateLimitsCountThePeerWithoutAProxyInFront(t *testing.T) {
	// Arrange: only what the chart refuses to render without.
	layers := t.TempDir()
	if err := os.MkdirAll(filepath.Join(layers, "shared"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layers, "shared", "traefik.yaml"), []byte("webTLS:\n  terminatedUpstream: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	out, err := template(t, layers, "platform", platformTraefik(t))

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for entryPoint, limits := range rateLimitsByEntryPoint(dynamicFiles(t, out)) {
		for name, criterion := range limits {
			if criterion.IPStrategy != nil {
				t.Errorf("%s: %s counts X-Forwarded-For", entryPoint, name)
			}
		}
	}
}
