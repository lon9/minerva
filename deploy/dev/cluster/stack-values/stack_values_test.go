// Package stackvalues guards the Kind stack's release manifest (releases.tsv),
// the per-release values files next to it and the stack.sh that installs them
// (docs/todo/kind-stack-implementation-todo.md, Phase 1). The invariants are the ones
// that broke when the stack was assembled by hand: a chart missing a required
// value, a Secret referenced under one name and created under another, a
// release installed before what it depends on, and issuer URLs that drifted
// apart between Hydra and its verifiers.
package stackvalues

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	helmChartsDir = "../../../helm"
	manifestFile  = "releases.tsv"
	stackScript   = "../stack.sh"
)

type release struct {
	name, chart, namespace string
}

func loadReleases(t *testing.T) []release {
	t.Helper()
	raw, err := os.ReadFile(manifestFile)
	if err != nil {
		t.Fatalf("read %s: %v", manifestFile, err)
	}
	var out []release
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			t.Fatalf("%s: want `release chart namespace`, got %q", manifestFile, line)
		}
		out = append(out, release{name: f[0], chart: f[1], namespace: f[2]})
	}
	if len(out) == 0 {
		t.Fatalf("%s lists no release", manifestFile)
	}
	return out
}

func loadValues(t *testing.T, r release) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(r.name + ".yaml")
	if err != nil {
		t.Fatalf("release %s has no values file: %v", r.name, err)
	}
	var v map[string]any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s.yaml: %v", r.name, err)
	}
	return v
}

// lookup walks a dotted path through nested maps; "" when absent or not a string.
func lookup(v map[string]any, path string) string {
	var cur any = v
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[p]
	}
	s, _ := cur.(string)
	return s
}

func walk(path string, node any, fn func(path string, node any)) {
	fn(path, node)
	switch n := node.(type) {
	case map[string]any:
		for k, c := range n {
			walk(path+"."+k, c, fn)
		}
	case []any:
		for _, c := range n {
			walk(path+"[]", c, fn)
		}
	}
}

func TestEveryReleaseHasValuesAndChart(t *testing.T) {
	rels := loadReleases(t)
	listed := map[string]bool{}
	for _, r := range rels {
		if listed[r.name] {
			t.Errorf("release %s listed twice", r.name)
		}
		listed[r.name] = true
		if _, err := os.Stat(filepath.Join(helmChartsDir, r.chart, "Chart.yaml")); err != nil {
			t.Errorf("release %s: chart %s not found: %v", r.name, r.chart, err)
		}
		if _, err := os.Stat(r.name + ".yaml"); err != nil {
			t.Errorf("release %s: no values file", r.name)
		}
	}
	files, _ := filepath.Glob("*.yaml")
	for _, f := range files {
		if name := strings.TrimSuffix(f, ".yaml"); !listed[name] && f != "_global.yaml" {
			t.Errorf("%s is not a release in %s", f, manifestFile)
		}
	}
}

// A required value left empty fails at render time, so rendering every release
// with only its own values file is the "no chart is missing a required value"
// check.
func TestEveryReleaseRenders(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	for _, r := range loadReleases(t) {
		t.Run(r.name, func(t *testing.T) {
			cmd := exec.Command("helm", "template", r.name, filepath.Join(helmChartsDir, r.chart),
				"--namespace", r.namespace, "-f", "_global.yaml", "-f", r.name+".yaml")
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("helm template: %v\n%s", err, stderr.String())
			}
			for _, name := range namedPorts(out.String()) {
				if len(name) > maxPortNameLen {
					t.Errorf("port name %q is %d characters, the apiserver accepts at most %d", name, len(name), maxPortNameLen)
				}
			}
		})
	}
}

// IANA_SVC_NAME: a named port (container port, Service targetPort) is at most 15 characters.
const maxPortNameLen = 15

var namedPort = regexp.MustCompile(`(?m)(?:^\s*-?\s*name:\s*(\S+)\n\s+(?:containerPort|port):|^\s*targetPort:\s*([A-Za-z][A-Za-z0-9-]*)\s*$)`)

func namedPorts(rendered string) []string {
	var names []string
	for _, m := range namedPort.FindAllStringSubmatch(rendered, -1) {
		names = append(names, m[1]+m[2])
	}
	return names
}

var (
	secretLeafKey = regexp.MustCompile(`(?i)(password|passwd|apikey|token|secret|private)$`)
	userinfoURL   = regexp.MustCompile(`://[^/\s:@]+:[^@\s]+@`)
)

// secretNameKeys hold the *name* of a Secret, not a credential; the chart's key name is fixed
// (the Orchestrator's and database-backup-credentials' backup.credentialsSecret).
var secretNameKeys = map[string]bool{"credentialsSecret": true}

// Values land in the Helm release Secret and in git; credentials are only ever
// referenced by Secret name.
func TestNoPlaintextSecretsInValues(t *testing.T) {
	for _, r := range loadReleases(t) {
		walk(r.name, loadValues(t, r), func(path string, node any) {
			s, ok := node.(string)
			if !ok || s == "" {
				return
			}
			key := path[strings.LastIndex(path, ".")+1:]
			if secretLeafKey.MatchString(key) && !secretNameKeys[key] {
				t.Errorf("%s holds a literal in a credential-named key; reference a Secret instead", path)
			}
			if userinfoURL.MatchString(s) {
				t.Errorf("%s embeds credentials in a URL", path)
			}
		})
	}
}

var provisioned = regexp.MustCompile(`(?m)^\s*(ensure_secret|ensure_secret_if_absent|ensure_basic_auth|ensure_configmap)\s+(\S+)\s+(\S+)`)

// provisionedObjects are the "namespace/name" objects stack.sh creates.
func provisionedObjects(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(stackScript)
	if err != nil {
		t.Fatalf("read %s: %v", stackScript, err)
	}
	out := map[string]bool{}
	for _, m := range provisioned.FindAllStringSubmatch(string(raw), -1) {
		out[m[2]+"/"+m[3]] = true
	}
	// scripts/pubsub-dev-nats -production writes pubsub-admin's system creds Secret;
	// TestPubSubSecretNamesMatchTheBootstrapScript pins its flags to the values files.
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.Contains(l, "pubsub-dev-nats") && strings.Contains(l, "-production") {
			ns := regexp.MustCompile(`\s-namespace\s+(\S+)`).FindStringSubmatch(l)
			creds := regexp.MustCompile(`\s-creds-secret\s+([^\s)]+)`).FindStringSubmatch(l)
			if ns != nil && creds != nil {
				out[ns[1]+"/"+creds[1]] = true
			}
		}
	}
	return out
}

// referencedObjects are the Secret/ConfigMap names a values tree points at.
func referencedObjects(r release, v map[string]any) map[string]bool {
	need := map[string]bool{}
	walk("", v, func(path string, node any) {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		if name, _ := m["name"].(string); name != "" {
			if _, hasKey := m["key"]; hasKey && strings.HasSuffix(path, "Ref") {
				need[name] = true
			}
		}
		if ref, ok := m["secretRef"].(map[string]any); ok {
			if name, _ := ref["name"].(string); name != "" {
				need[name] = true
			}
		}
		for _, k := range []string{"configMapName", "usersSecretName"} {
			if name, _ := m[k].(string); name != "" {
				need[name] = true
			}
		}
	})
	if r.chart == "postgres" {
		if name := lookup(v, "backup.credentialsSecret"); name != "" {
			need[name] = true
		}
		prefix := lookup(v, "passwordSecretPrefix")
		if prefix == "" {
			prefix = "postgres-"
		}
		dbs, _ := v["databases"].([]any)
		for _, d := range dbs {
			if m, ok := d.(map[string]any); ok {
				need[prefix+m["name"].(string)] = true
			}
		}
	}
	return need
}

// Every Secret/ConfigMap a values file names must be created by stack.sh in the
// release's own namespace, under exactly that name.
func TestReferencedSecretsAreProvisioned(t *testing.T) {
	have := provisionedObjects(t)
	for _, r := range loadReleases(t) {
		for name := range referencedObjects(r, loadValues(t, r)) {
			if !have[r.namespace+"/"+name] {
				t.Errorf("release %s references %s/%s, but stack.sh does not create it", r.name, r.namespace, name)
			}
		}
	}
}

// Dependencies found while deploying by hand (docs/todo/helm-core-services-implementation-todo.md).
func TestInstallOrder(t *testing.T) {
	pos := map[string]int{}
	for i, r := range loadReleases(t) {
		pos[r.name] = i
	}
	before := [][2]string{
		{"cloudnative-pg", "postgres"},
		{"postgres", "hydra"},
		{"postgres", "iam-admin"},
		{"hydra", "iam-authz"},
		{"iam-nodeagent", "iam-authz"},
		{"iam-authz", "iam-admin"},
		{"valkey", "iam-authz"},
		{"valkey", "iam-admin"},
		{"nats", "iam-admin"},
		{"nats", "project-admin"},
		{"notification-admin", "notification-worker"},
		{"clickhouse", "audit-admin"},
		{"audit-admin", "audit-writer"},
		{"workload-rbac", "storage-controller"},
		{"iam-admin", "traefik"},
		{"traefik", "web-console"},
	}
	for _, p := range before {
		a, okA := pos[p[0]]
		b, okB := pos[p[1]]
		if !okA || !okB {
			continue // the stack grows in phases; an unlisted release has no order to check
		}
		if a >= b {
			t.Errorf("%s must be installed before %s", p[0], p[1])
		}
	}
}

// The issuer is the `iss` of every token: Hydra mints it and each verifier must
// be configured with exactly the same string.
func TestIssuerMatchesAcrossReleases(t *testing.T) {
	byName := map[string]map[string]any{}
	for _, r := range loadReleases(t) {
		byName[r.name] = loadValues(t, r)
	}
	hydra, ok := byName["hydra"]
	if !ok {
		t.Skip("hydra not in the stack yet")
	}
	issuer := lookup(hydra, "urls.issuer")
	if !strings.HasPrefix(issuer, "https://") {
		t.Errorf("hydra urls.issuer %q must be https (Hydra rejects http outside dev mode)", issuer)
	}
	if hook := lookup(hydra, "tokenHookURL"); !strings.HasSuffix(hook, "/iam/token-hook") {
		t.Errorf("hydra tokenHookURL %q must end with /iam/token-hook", hook)
	}
	verifiers := map[string]string{
		"iam-authz":           "jwt.issuer",
		"audit-writer":        "jwt.issuer",
		"organization-admin":  "jwt.issuer",
		"notification-worker": "config.jwtIssuer",
		"mcp-adapter":         "config.jwtIssuer",
	}
	for rel, path := range verifiers {
		v, ok := byName[rel]
		if !ok {
			continue
		}
		if got := lookup(v, path); got != issuer {
			t.Errorf("%s %s = %q, want hydra's issuer %q", rel, path, got, issuer)
		}
	}
}

// Kind has no LoadBalancer implementation: a LoadBalancer Service stays
// <pending> forever. The internal entryPoint only accepts listed peers, and the
// callers of the platform RPCs (iam, project, notification, ...) are the ones
// that must be listed or the services cannot reach each other through Traefik.
func TestTraefikFitsKind(t *testing.T) {
	var tr *release
	for _, r := range loadReleases(t) {
		if r.name == "traefik" {
			r := r
			tr = &r
		}
	}
	if tr == nil {
		t.Fatal("traefik is not in the stack yet")
	}
	v := loadValues(t, *tr)
	up, _ := v["traefik"].(map[string]any)
	svc, _ := up["service"].(map[string]any)
	spec, _ := svc["spec"].(map[string]any)
	if got := spec["type"]; got != "ClusterIP" {
		t.Errorf("traefik.service.spec.type = %v, want ClusterIP (kind has no LoadBalancer)", got)
	}
	np, _ := v["networkPolicy"].(map[string]any)
	from, _ := np["internalFrom"].([]any)
	if len(from) == 0 {
		t.Fatal("networkPolicy.internalFrom is empty: nobody could reach the internal entryPoint")
	}
	seen := map[string]bool{}
	for _, f := range from {
		m, _ := f.(map[string]any)
		sel, _ := m["namespaceSelector"].(map[string]any)
		ml, _ := sel["matchLabels"].(map[string]any)
		if ns, ok := ml["kubernetes.io/metadata.name"].(string); ok {
			seen[ns] = true
		}
	}
	// project-admin dials iamPlatformAdminAddr (the internal entryPoint).
	for _, ns := range []string{"project", "notification", "storage"} {
		if !seen[ns] {
			t.Errorf("internalFrom lacks namespace %s", ns)
		}
	}
}

// The Console is a static SPA that runs in the browser: every URL it is given
// must be reachable from the host (port-forwards), not an in-cluster name, and
// its redirect URI must be one IAM Admin registers for the web-console client.
// mcp-adapter verifies tokens as the Gateway audience and dials Traefik.
func TestConsoleAndMCPAdapterWiring(t *testing.T) {
	byName := map[string]map[string]any{}
	for _, r := range loadReleases(t) {
		byName[r.name] = loadValues(t, r)
	}
	wc, ok := byName["web-console"]
	if !ok {
		t.Fatal("web-console is not in the stack yet")
	}
	for _, p := range []string{"config.hydraPublicUrl", "config.redirectUri"} {
		if got := lookup(wc, p); strings.Contains(got, ".svc") || !strings.HasPrefix(got, "http://localhost:") {
			t.Errorf("web-console %s = %q, want a host-reachable http://localhost:<port> URL", p, got)
		}
	}
	// routers.yml sends the SPA to web-console-static.web.svc.cluster.local:80.
	var ns string
	for _, r := range loadReleases(t) {
		if r.name == "web-console" {
			ns = r.namespace
		}
	}
	if ns != "web" {
		t.Errorf("web-console namespace = %q, want web (traefik routers.yml backend)", ns)
	}
	if ia, ok := byName["iam-admin"]; ok {
		clients, _ := ia["clients"].(map[string]any)
		web, _ := clients["webConsole"].(map[string]any)
		if got := web["clientID"]; got != lookupAny(wc, "config.hydraClientId") {
			t.Errorf("iam-admin clients.webConsole.clientID = %v, want web-console's hydraClientId", got)
		}
		uris, _ := web["redirectURLs"].([]any)
		want := lookup(wc, "config.redirectUri")
		found := false
		for _, u := range uris {
			found = found || u == want
		}
		if !found {
			t.Errorf("iam-admin clients.webConsole.redirectURLs lacks %q", want)
		}
	}
	if mcp, ok := byName["mcp-adapter"]; ok {
		if got := lookup(mcp, "config.controlPlaneEndpoint"); !strings.HasPrefix(got, "traefik.traefik.svc") {
			t.Errorf("mcp-adapter config.controlPlaneEndpoint = %q, want Traefik's public entryPoint", got)
		}
	} else {
		t.Error("mcp-adapter is not in the stack yet")
	}
}

func lookupAny(v map[string]any, path string) any {
	var cur any = v
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

// Enabling an OPT_IN service reaches IAM only through NATS (ADR-0100): without
// the subscriber, `project services enable` is recorded but every authz check
// keeps answering "service not enabled". Both ends must point at the same broker.
func TestEnablementEventsReachIAM(t *testing.T) {
	const url = "nats://nats.nats.svc.cluster.local:4222"
	for _, name := range []string{"iam-admin", "project-admin"} {
		v := loadValues(t, release{name: name})
		if got := lookup(v, "nats.url"); got != url {
			t.Errorf("%s: nats.url = %q, want %q", name, got, url)
		}
		nats, _ := v["nats"].(map[string]any)
		if got := fmt.Sprint(nats["replicas"]); got != "1" {
			t.Errorf("%s: nats.replicas = %s, want 1 on a single-node NATS", name, got)
		}
	}
}
