package traefik

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// UsageSourceService (ADR-0123) shows what every tenant is running and storing,
// so it is served only on the sources' internal listeners. A router on the
// public "web" entryPoint whose rule could reach it would hand that to anyone
// holding a valid token (ForwardAuth only authenticates), so no public router
// may match its path, either by naming it or by a prefix that covers it.
func TestRouters_NoPublicRouterCanReachUsageSourceService(t *testing.T) {
	const usagePath = "/paas.metering.v1.UsageSourceService/GetSnapshot"
	files, err := filepath.Glob("*routers.yml")
	if err != nil {
		t.Fatal(err)
	}
	localFiles, err := filepath.Glob("../../../dev/traefik/local/*routers.yml")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, localFiles...)
	if len(files) == 0 {
		t.Fatal("no router files found")
	}
	for _, path := range files {
		t.Run(path, func(t *testing.T) {
			cfg := loadRoutersConfigFile(t, path)
			for name, r := range cfg.HTTP.Routers {
				if !slices.Contains(r.EntryPoints, "web") {
					continue
				}
				if strings.Contains(r.Rule, "UsageSourceService") {
					t.Errorf("public router %q rule %q names UsageSourceService", name, r.Rule)
				}
				for _, prefix := range pathPrefixes(r.Rule) {
					if strings.HasPrefix(usagePath, prefix) && prefix != "/" {
						t.Errorf("public router %q has PathPrefix(%q), which covers %s", name, prefix, usagePath)
					}
				}
			}
		})
	}
}

// pathPrefixes returns the argument of every PathPrefix(`...`) in a Traefik rule.
func pathPrefixes(rule string) []string {
	var out []string
	rest := rule
	for {
		i := strings.Index(rest, "PathPrefix(`")
		if i < 0 {
			return out
		}
		rest = rest[i+len("PathPrefix(`"):]
		j := strings.Index(rest, "`")
		if j < 0 {
			return out
		}
		out = append(out, rest[:j])
		rest = rest[j:]
	}
}
