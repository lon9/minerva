package traefik

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Traefik sends every request for an h2c upstream over one connection. When the node behind it dies
// that connection answers nothing, and without a ping each request waits for the kernel to give up,
// about 15 minutes (found by stopping a node on 2026-12-26).
func TestEveryH2CUpstreamNoticesADeadConnection(t *testing.T) {
	const transport = "h2c-upstream"
	files, err := filepath.Glob("*.yml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no dynamic files (%v)", err)
	}
	defined, seen := false, 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			HTTP struct {
				ServersTransports map[string]struct {
					ForwardingTimeouts map[string]string `yaml:"forwardingTimeouts"`
				} `yaml:"serversTransports"`
				Services map[string]struct {
					LoadBalancer struct {
						ServersTransport string `yaml:"serversTransport"`
						Servers          []struct {
							URL string `yaml:"url"`
						} `yaml:"servers"`
					} `yaml:"loadBalancer"`
				} `yaml:"services"`
			} `yaml:"http"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if tr, ok := doc.HTTP.ServersTransports[transport]; ok {
			defined = true
			for _, key := range []string{"readIdleTimeout", "pingTimeout"} {
				if tr.ForwardingTimeouts[key] == "" {
					t.Errorf("%s: %s has no %s", f, transport, key)
				}
			}
		}
		for name, svc := range doc.HTTP.Services {
			for _, s := range svc.LoadBalancer.Servers {
				if !strings.HasPrefix(s.URL, "h2c://") {
					continue
				}
				seen++
				if svc.LoadBalancer.ServersTransport != transport {
					t.Errorf("%s: %s does not use %s", f, name, transport)
				}
			}
		}
	}
	if !defined || seen == 0 {
		t.Errorf("transport defined: %v, h2c upstreams: %d", defined, seen)
	}
}
