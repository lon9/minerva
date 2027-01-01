package wire_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func docs(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var out []map[string]any
	dec := yaml.NewDecoder(strings.NewReader(raw))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			if err.Error() == "EOF" {
				return out
			}
			t.Fatalf("parse: %v\n%s", err, raw)
		}
		if doc != nil {
			out = append(out, doc)
		}
	}
}

// nats.<domain> inside the Platform must be the nats-tenant Service itself: pubsub-admin and the
// trigger dispatcher then verify the public certificate and need no TLS-first handshake, which
// only Traefik's SNI router requires. k3s imports *.override keys of coredns-custom into the
// server block.
func TestPlatformCoreDNSPointsTheTenantNATSNameAtItsService(t *testing.T) {
	// Act
	got := docs(t, render(t, `mc_platform_coredns mc.example.com`))

	// Assert
	if len(got) != 1 || got[0]["kind"] != "ConfigMap" {
		t.Fatalf("documents = %v, want one ConfigMap", got)
	}
	meta := got[0]["metadata"].(map[string]any)
	if meta["name"] != "coredns-custom" || meta["namespace"] != "kube-system" {
		t.Errorf("metadata = %v, want kube-system/coredns-custom (k3s' extension point)", meta)
	}
	rule, _ := got[0]["data"].(map[string]any)["minerva-nats.override"].(string)
	for _, want := range []string{"rewrite stop", "name exact nats.mc.example.com. nats-tenant.nats-tenant.svc.cluster.local.", "answer auto"} {
		if !strings.Contains(rule, want) {
			t.Errorf("override lacks %q:\n%s", want, rule)
		}
	}
}

func TestDNS01IssuerAndCertificatesAreTheCommittedManifestsFilledIn(t *testing.T) {
	// Act
	issuer := render(t, `mc_dns01_issuer ops@example.com https://acme.invalid/directory`)
	nats := docs(t, render(t, `mc_nats_certificate mc.example.com`))
	apps := docs(t, render(t, `mc_apps_certificate w1.apps.mc.example.com`))

	// Assert
	parsed := docs(t, issuer)
	acme := parsed[0]["spec"].(map[string]any)["acme"].(map[string]any)
	if parsed[0]["metadata"].(map[string]any)["name"] != "apps-acme-dns01" || acme["email"] != "ops@example.com" || acme["server"] != "https://acme.invalid/directory" {
		t.Errorf("issuer = %v", parsed[0])
	}
	solver := acme["solvers"].([]any)[0].(map[string]any)["dns01"].(map[string]any)["cloudflare"].(map[string]any)["apiTokenSecretRef"].(map[string]any)
	if solver["name"] != "cloudflare-api-token" || solver["key"] != "api-token" {
		t.Errorf("solver secret = %v", solver)
	}
	if strings.Contains(issuer, "__") {
		t.Errorf("a placeholder is left:\n%s", issuer)
	}
	for want, cert := range map[string]map[string]any{"nats.mc.example.com": nats[0], "*.w1.apps.mc.example.com": apps[0]} {
		spec := cert["spec"].(map[string]any)
		if names := spec["dnsNames"].([]any); len(names) != 1 || names[0] != want {
			t.Errorf("dnsNames = %v, want %s", names, want)
		}
		if spec["issuerRef"].(map[string]any)["name"] != "apps-acme-dns01" {
			t.Errorf("issuerRef = %v", spec["issuerRef"])
		}
	}
	if meta := nats[0]["metadata"].(map[string]any); meta["namespace"] != "nats-tenant" || nats[0]["spec"].(map[string]any)["secretName"] != "nats-tenant-tls" {
		t.Errorf("nats certificate %v must fill the Secret nats-tenant mounts", meta)
	}
}

// A workload node pulls tenant images from the Platform's registry with the Pod's own token
// (ADR-0132): the provider must match that host and ask for the audience IAM expects.
func TestPullCredentialConfigMatchesTheRegistryAndTheAudienceIAMExpects(t *testing.T) {
	// Arrange
	iam := mustRead(t, "../../../dev/cluster/stack-values/iam-admin.yaml")

	// Act
	got := docs(t, render(t, `mc_pull_credential_config mc.example.com`))

	// Assert
	provider := got[0]["providers"].([]any)[0].(map[string]any)
	if provider["name"] != "registry-credential-provider" {
		t.Errorf("name = %v, want the binary's file name", provider["name"])
	}
	if match := provider["matchImages"].([]any); !slices.Equal(match, []any{"registry.mc.example.com"}) {
		t.Errorf("matchImages = %v", match)
	}
	audience := provider["tokenAttributes"].(map[string]any)["serviceAccountTokenAudience"].(string)
	if !strings.Contains(iam, "pullAudience: "+audience) {
		t.Errorf("audience %q is not iam-admin's workloadIdentity.pullAudience", audience)
	}
}

// The bootstrap writes several values files per release (client id, login providers); helmfile
// reads one per release.
func TestMergeBootstrapOverlaysJoinsEachReleasesFiles(t *testing.T) {
	// Arrange
	in, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
	for path, body := range map[string]string{
		"iam-admin/hydra-client.yaml":                    "hydra:\n  clientID: abc\n",
		"iam-admin/login.yaml":                           "login:\n  providers: '[]'",
		"function/hydra-client-admin.yaml":               "admin:\n  hydra:\n    clientID: a\n",
		"clusters/w1/orchestrator/x.yaml":                "notification:\n  hydraClientID: w1\n",
		"clusters/w1/build-controller/hydra-client.yaml": "hydra:\n  clientID: bc-w1\n",
	} {
		full := filepath.Join(in, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	render(t, `mc_merge_overlays `+in+` `+out+`/platform; mc_merge_overlays `+in+`/clusters/w1 `+out+`/w1`)

	// Assert
	iam := parse(t, mustRead(t, out+"/platform/iam-admin.yaml"))
	if iam["hydra"] == nil || iam["login"] == nil {
		t.Errorf("iam-admin = %v, want both files' keys", iam)
	}
	if _, err := os.Stat(out + "/platform/clusters.yaml"); err == nil {
		t.Error("the workload clusters' overlays leaked into the Platform's")
	}
	// build-controller presents the same client to the registry's token endpoint.
	bc := parse(t, mustRead(t, out+"/w1/build-controller.yaml"))
	token, _ := bc["config"].(map[string]any)
	if token == nil || token["registryToken"].(map[string]any)["clientID"] != "bc-w1" {
		t.Errorf("w1 build-controller = %v, want config.registryToken.clientID", bc)
	}
}

// Sourced for its functions, the dev stack script must define them and do nothing: the Vultr
// prerequisites reuse its secret generation.
func TestDevStackScriptCanBeSourcedForItsFunctionsAlone(t *testing.T) {
	// Arrange
	state := t.TempDir()
	script := `STACK_LIB_ONLY=1 . ../../../dev/cluster/stack.sh && declare -F provision_secrets write_login_overlay ensure_alertmanager_webhook_secret ensure_alertmanager_bridge_secrets vendor_cnpg_chart && echo "$HERE"`

	// Act
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "DEV_CLUSTER_STATE_DIR="+state, "DEV_CLUSTER_KUBECONFIG="+state+"/none")
	out, err := cmd.CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("source: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "deploy/dev/cluster\n") {
		t.Errorf("HERE does not resolve to the script's own directory:\n%s", out)
	}
}

// storage.sh would otherwise register a StorageCell by hand: a fresh Platform has no CRD for it yet,
// and the `storage-cell` release cannot adopt an object it did not create.
func TestPlatformPrereqsLeaveTheStorageCellToItsRelease(t *testing.T) {
	// Arrange: a repository whose storage.sh only records what it was told, and no-op neighbours
	repo, state := t.TempDir(), t.TempDir()
	dir := filepath.Join(repo, "deploy", "dev", "cluster")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(repo, "seen")
	fake := "#!/bin/sh\necho \"skip=$SKIP_STORAGE_CELL\" >" + seen + "\n"
	if err := os.WriteFile(filepath.Join(dir, "storage.sh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	mustRead(t, "prereqs.sh")
	script := `set -euo pipefail
. ./lib.sh
. ./prereqs.sh
REPO=$1 STATE=$2 PD=mc.example.com
log() { :; }; kc() { echo none; }; k() { cat >/dev/null; }
ensure_namespaces() { :; }; manifest_namespaces() { :; }; install_cert_manager() { :; }
apply_dns01_issuer() { :; }; vendor_charts() { :; }; dev_stack() { :; }; merge_bootstrap() { :; }
wait_certificate() { :; }; mc_nats_certificate() { :; }; mc_platform_coredns() { :; }
prereqs_platform </dev/null`

	// Act
	out, err := exec.Command("bash", "-c", script, "bash", repo, state).CombinedOutput()

	// Assert
	if err != nil {
		t.Fatalf("prereqs_platform: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(mustRead(t, seen)); got != "skip=1" {
		t.Errorf("storage.sh was run with %q, want skip=1", got)
	}
}

// A checkout without a .env (a fresh clone, a worktree) has no URL to read: the step must install
// the placeholder, not stop the whole installation without a message.
func TestAlertmanagerURLSecretsGetAPlaceholderWithoutADotEnv(t *testing.T) {
	for step, want := range map[string]string{
		"ensure_alertmanager_webhook_secret":   "alertmanager-webhook --from-literal=webhook-url=https://discord.invalid/",
		"ensure_alertmanager_heartbeat_secret": "alertmanager-heartbeat --from-literal=ping-url=https://heartbeat.invalid/",
	} {
		t.Run(step, func(t *testing.T) {
			if got := alertmanagerSecretCalls(t, t.TempDir(), step); !strings.Contains(got, want) {
				t.Errorf("no placeholder Secret was created:\n%s", got)
			}
		})
	}
}

func TestAlertmanagerHeartbeatSecretTakesTheURLOfTheDotEnv(t *testing.T) {
	root := t.TempDir()
	env := "ALERTMANAGER_WEBHOOK_URL=https://chat.test/a\nALERTMANAGER_HEARTBEAT_URL='https://ping.test/b'\n"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	got := alertmanagerSecretCalls(t, root, "ensure_alertmanager_heartbeat_secret")
	if !strings.Contains(got, "alertmanager-heartbeat --from-literal=ping-url=https://ping.test/b ") {
		t.Errorf("the Secret does not carry the URL:\n%s", got)
	}
}

// alertmanagerSecretCalls runs one step of stack.sh for the repository at root and returns the
// kubectl calls it made; no Secret exists yet.
func alertmanagerSecretCalls(t *testing.T, root, step string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	fake := "#!/bin/sh\necho \"$*\" >>" + calls + "\ncase \"$*\" in *'get secret'*) exit 1 ;; *'apply -f -'*) cat >/dev/null ;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	// Separate statements: in an && list bash switches set -e off inside the function.
	script := `STACK_LIB_ONLY=1 . ../../../dev/cluster/stack.sh; ROOT=$1; ` + step + `; echo reached`
	cmd := exec.Command("bash", "-c", script, "bash", root)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DEV_CLUSTER_STATE_DIR="+t.TempDir(), "DEV_CLUSTER_KUBECONFIG="+root+"/none")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "reached") {
		t.Fatalf("%s: %v\n%s", step, err, out)
	}
	return mustRead(t, calls)
}

// The platform chart runs the Pooler by default, so the DSNs the wiring writes
// must point at it, or the services connect to the primary directly (OPS-06).
func TestPlatformDSNsGoThroughThePooler(t *testing.T) {
	script := `STATE=$(mktemp -d); REPO=$(git rev-parse --show-toplevel); DEV_CLUSTER_KUBECONFIG=/dev/null; ` +
		`kc() { echo /dev/null; }; . ./prereqs.sh; dev_stack platform eval 'echo "$PG_HOST"'`

	out, err := exec.Command("bash", "-c", script).CombinedOutput()

	if err != nil {
		t.Fatalf("dev_stack: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "postgres-pooler-rw.postgres.svc.cluster.local:5432" {
		t.Errorf("PG_HOST = %q, want the session Pooler", got)
	}
}

// helmfile builds each chart's dependencies itself, and helm refuses that for a repository it does not
// know, also when the archive is already there (a checkout used with another helm configuration). An
// archive of another version than Chart.yaml names is not the chart's dependency: it is fetched again.
func TestVendorChartsRegistersTheRepositoryAndFetchesAnOutdatedArchive(t *testing.T) {
	mustRead(t, "prereqs.sh")
	for status, wantFetch := range map[string]bool{"ok": false, "wrong version": true, "missing": true} {
		t.Run(status, func(t *testing.T) {
			repo := t.TempDir()
			chart := filepath.Join(repo, "deploy", "helm", "flagger")
			if err := os.MkdirAll(chart, 0o755); err != nil {
				t.Fatal(err)
			}
			yaml := "dependencies:\n  - name: flagger\n    repository: https://flagger.test\n"
			if err := os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte(yaml), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("bash", "-c", `set -euo pipefail
. ./prereqs.sh
REPO=$1 STATUS=$2
helm() {
  echo "helm $*" >&2
  if [ "$1 $2" = "dependency list" ]; then printf 'NAME\tVERSION\tREPOSITORY\tSTATUS\nflagger\t1.0.0\thttps://flagger.test\t%s\n\n' "$STATUS"; fi
}
vendor_charts flagger`, "bash", repo, status).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "helm repo add minerva-flagger https://flagger.test") {
				t.Errorf("the repository was not registered: %v\n%s", err, out)
			}
			if got := strings.Contains(string(out), "dependency build"); got != wantFetch {
				t.Errorf("fetched = %v, want %v:\n%s", got, wantFetch, out)
			}
		})
	}
}
