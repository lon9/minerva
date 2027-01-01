package helm

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// preStopSeconds is how long a Pod keeps serving after Kubernetes starts to stop it.
// SIGTERM and the removal of its endpoint happen at the same moment, but the nodes
// learn of the removal a moment later. Without the wait, Traefik and direct callers
// are refused by a Pod that no longer listens (502, seen in the second window).
const preStopSeconds = 10

// directCallees are the services other Pods call without Traefik in between.
var directCallees = []string{"iam-authz", "audit-writer", "notification-worker", "organization-admin"}

// drainTemplates names the template of each upstream whose chart does not follow
// <service>/templates/deployment.yaml.
var drainTemplates = map[string]string{
	"function-admin":     "function/templates/admin-deployment.yaml",
	"hydra-public":       "hydra/templates/deployment.yaml",
	"seaweedfs-s3":       "seaweedfs/templates/s3-gateway.yaml",
	"web-console-static": "web-console/templates/deployment.yaml",
	"zot":                "zot/templates/_helpers.tpl",
}

// extraDrained are reached through routes the dynamic files do not hold.
var extraDrained = []string{"operator-console", "workload-auth"}

var upstreamRe = regexp.MustCompile(`(?m)^\s*(?:- url|address):\s*"(?:h2c|http)://([a-z0-9-]+)\.`)

func drainedTemplates(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("traefik/dynamic/*.yml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no Traefik dynamic files: %v", err)
	}
	names := append(append([]string{}, directCallees...), extraDrained...)
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range upstreamRe.FindAllStringSubmatch(string(body), -1) {
			names = append(names, m[1])
		}
	}
	templates := map[string]string{}
	for _, n := range names {
		path := drainTemplates[n]
		if path == "" {
			path = n + "/templates/deployment.yaml"
		}
		templates[n] = path
	}
	if len(templates) < 25 {
		t.Fatalf("found only %d upstreams; the Traefik files changed shape", len(templates))
	}
	return templates
}

var preStopRe = regexp.MustCompile(`preStop:\s*\{\s*sleep:\s*\{\s*seconds:\s*(\d+)\s*\}\s*\}`)

func TestEveryServiceBehindALoadBalancerServesUntilItsEndpointIsGone(t *testing.T) {
	for name, path := range drainedTemplates(t) {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.FromSlash(path))
			if err != nil {
				t.Fatal(err)
			}
			m := preStopRe.FindStringSubmatch(string(body))
			if m == nil {
				t.Fatalf("%s: no preStop sleep; a rolling update answers 502 while its Pods stop", path)
			}
			if got, _ := strconv.Atoi(m[1]); got != preStopSeconds {
				t.Errorf("%s: preStop sleep = %ds, want %ds", path, got, preStopSeconds)
			}
		})
	}
}
