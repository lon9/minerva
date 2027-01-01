package join_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

var implementedSteps = []string{"prerequisites", "trust", "network", "mtls", "components", "platform",
	"trusted-services", "cache-sync", "components-again", "existing-clusters"}

func TestRun_TheFirstClusterIsJoinedByEveryStep(t *testing.T) {
	f := newFixture(t)

	result := f.run()

	for _, name := range implementedSteps {
		if c := checkNamed(t, result, name); c.Status != preflight.StatusPass {
			t.Errorf("%s = %+v\n%s", name, c, f.log.String())
		}
	}
	if err := result.Err(); err != nil {
		t.Errorf("Err = %v, want a joined cluster", err)
	}
}

func TestRun_AStepThatFailsStopsTheOnesAfterItAndARerunFinishes(t *testing.T) {
	f := newFixture(t)
	f.target.notReady["Certificate/traefik/apps-wildcard"] = true

	first := f.run()

	if c := checkNamed(t, first, "prerequisites"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "apps-wildcard") {
		t.Fatalf("prerequisites = %+v", c)
	}
	if c := checkNamed(t, first, "mtls"); c.Status != preflight.StatusSkip || !strings.Contains(c.Detail, "not run") {
		t.Errorf("mtls = %+v, want not run", c)
	}
	if _, _, ran := f.command("helmfile"); ran || f.world.index("platform apply") >= 0 {
		t.Errorf("a later step changed something: %v", f.world.changes)
	}

	delete(f.target.notReady, "Certificate/traefik/apps-wildcard")
	f.fail["helmfile"] = errors.New("release traefik failed")
	second := f.run()
	if c := checkNamed(t, second, "components"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "release traefik failed") {
		t.Fatalf("components = %+v", c)
	}

	delete(f.fail, "helmfile")
	third := f.run()
	for _, name := range implementedSteps {
		if c := checkNamed(t, third, name); c.Status != preflight.StatusPass {
			t.Errorf("%s = %+v", name, c)
		}
	}
}

// A rerun after the bootstrap must not put the placeholder back over a
// client's real secret.
func TestRun_KeepsSecretsThatExist(t *testing.T) {
	f := newFixture(t)
	// Stops before the clients are registered.
	f.iam.asAutomation()
	f.run()
	if got := f.target.secretValue(t, "paas-system", "orchestrator-notification-hydra-client", "secret"); got != "bootstrap-placeholder" {
		t.Fatalf("placeholder = %q", got)
	}
	secret := f.target.objects[key("Secret", "paas-system", "orchestrator-notification-hydra-client")]
	secret.Object["stringData"] = map[string]any{"secret": "real"}

	f.run()

	if got := f.target.secretValue(t, "paas-system", "orchestrator-notification-hydra-client", "secret"); got != "real" {
		t.Errorf("secret = %q, want it kept", got)
	}
}

func TestRun_PrerequisitesOfTheNewCluster(t *testing.T) {
	f := newFixture(t)

	f.run()

	certManager, _, ran := f.command("upgrade --install cert-manager")
	if !ran || certManager.Env["KUBECONFIG"] != f.cfg.KubeconfigFile ||
		!strings.Contains(strings.Join(certManager.Args, " "), "--version v1.") {
		t.Errorf("cert-manager = %+v", certManager)
	}
	for _, namespace := range []string{"paas-system", "cert-manager", "traefik", "monitoring", "iam", "build", "database", "function", "routing"} {
		if _, ok := f.target.objects[key("Namespace", "", namespace)]; !ok {
			t.Errorf("no Namespace %s", namespace)
		}
	}
	if got := f.target.secretValue(t, "cert-manager", "cloudflare-api-token", "api-token"); got != "dns-token" {
		t.Errorf("DNS token = %q", got)
	}
	if got := f.target.secretValue(t, "monitoring", "alertmanager-webhook", "webhook-url"); got != "https://alerts.example.com/hook" {
		t.Errorf("webhook = %q", got)
	}
	for _, name := range [][2]string{
		{"build", "build-hydra-client"}, {"database", "database-admin-hydra-client"},
		{"function", "function-trigger-dispatcher-hydra-client"},
	} {
		f.target.secretValue(t, name[0], name[1], "secret")
	}
	for _, issuer := range []string{"apps-acme-dns01", "custom-domains-acme-http01"} {
		obj, ok := f.target.objects[key("ClusterIssuer", "", issuer)]
		if !ok {
			t.Fatalf("no ClusterIssuer %s", issuer)
		}
		raw, err := obj.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`"ops@example.com"`, `"https://acme.test/directory"`} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s lacks %s: %s", issuer, want, raw)
			}
		}
		if strings.Contains(string(raw), "__") || strings.Contains(string(raw), "letsencrypt") {
			t.Errorf("%s has a placeholder left: %s", issuer, raw)
		}
	}
	certificate := f.target.objects[key("Certificate", "traefik", "apps-wildcard")]
	if certificate == nil {
		t.Fatal("no tenant wildcard certificate")
	}
	raw, _ := certificate.MarshalJSON()
	if !strings.Contains(string(raw), `"*.w3.apps.tenants.test"`) {
		t.Errorf("certificate = %s", raw)
	}
	if len(f.fetched) != 2 || !strings.Contains(f.fetched[0], "/knative-v1.") {
		t.Errorf("fetched = %v", f.fetched)
	}
	// Our settings have their own field manager: under the same one as the
	// upstream manifest, applying that again would remove them.
	managers := f.target.managers[key("ConfigMap", "knative-serving", "config-features")]
	if len(managers) == 0 || managers[len(managers)-1] != "minerva-faas" {
		t.Errorf("config-features managers = %v", managers)
	}
}

func TestRun_DeliversTheClientCertificateAndTheServerCA(t *testing.T) {
	f := newFixture(t)

	f.run()

	if _, ok := f.platform.objects[key("Certificate", "cert-manager", "workload-client-w3")]; !ok {
		t.Fatalf("no client certificate for w3: %v", f.world.changes)
	}
	server := f.platform.objects[key("Certificate", "traefik", "minerva-workload-mtls")]
	raw, _ := server.MarshalJSON()
	if !strings.Contains(string(raw), "workload.platform.test") || strings.Contains(string(raw), "minerva.example") {
		t.Errorf("server certificate = %s", raw)
	}
	for _, target := range [][2]string{{"iam", "iam-nodeagent-backend-tls"}, {"traefik", "otlp-client-tls"}} {
		for field, want := range map[string]string{
			"tls.crt": "workload-client-w3 tls.crt", "tls.key": "workload-client-w3 tls.key", "ca.crt": "minerva-workload-mtls ca.crt",
		} {
			if got := f.target.secretValue(t, target[0], target[1], field); got != want {
				t.Errorf("%s/%s %s = %q, want %q", target[0], target[1], field, got, want)
			}
		}
	}
	for _, namespace := range []string{"paas-system", "build", "database", "function"} {
		obj := f.target.objects[key("ConfigMap", namespace, "platform-ca")]
		if obj == nil {
			t.Errorf("no platform-ca in %s", namespace)
		}
	}
	// The key of the client certificate must reach no output.
	if strings.Contains(f.log.String(), "tls.key") {
		t.Errorf("log = %s", f.log.String())
	}
}

func TestRun_InstallsTheComponentsFromTheValuesDirectory(t *testing.T) {
	f := newFixture(t)
	override := filepath.Join(f.cfg.ValuesDir, "w3", "values", "traefik.yaml")
	if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(override, []byte("keep: me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(f.cfg.ValuesDir, "w3", "generated", "stale.yaml")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("a: b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	f.run()

	helmfile, _, ran := f.command("helmfile")
	if !ran {
		t.Fatalf("helmfile did not run: %s", f.log.String())
	}
	if args := strings.Join(helmfile.Args, " "); !strings.HasSuffix(args, "deploy/helmfile/workload-cluster.yaml.gotmpl sync") {
		t.Errorf("args = %s", args)
	}
	want := map[string]string{
		"KUBECONFIG":                   f.cfg.KubeconfigFile,
		"MINERVA_BASE_VALUES_DIR":      filepath.Join(f.cfg.ValuesDir, "base"),
		"MINERVA_VALUES_DIR":           filepath.Join(f.cfg.ValuesDir, "shared"),
		"MINERVA_GENERATED_VALUES_DIR": filepath.Join(f.cfg.ValuesDir, "w3", "generated"),
		"MINERVA_CLUSTER_VALUES_DIR":   filepath.Join(f.cfg.ValuesDir, "w3", "values"),
		"MINERVA_BOOTSTRAP_VALUES_DIR": filepath.Join(f.cfg.ValuesDir, "w3", "bootstrap"),
	}
	for name, value := range want {
		if helmfile.Env[name] != value {
			t.Errorf("%s = %q, want %q", name, helmfile.Env[name], value)
		}
	}
	orchestrator, err := os.ReadFile(filepath.Join(f.cfg.ValuesDir, "w3", "generated", "orchestrator.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"w3.apps.tenants.test", "192.0.2.10/32", "198.51.100.1/32"} {
		if !strings.Contains(string(orchestrator), want) {
			t.Errorf("orchestrator values lack %s:\n%s", want, orchestrator)
		}
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a stale generated file stayed: %v", err)
	}
	if kept, err := os.ReadFile(override); err != nil || string(kept) != "keep: me\n" {
		t.Errorf("override = %q, %v", kept, err)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.ValuesDir, "platform", "connection.yaml")); err != nil {
		t.Errorf("the first join writes the Platform's file: %v", err)
	}
	// The certificates and Secrets the Pods mount come first.
	if f.world.index("otlp-client-tls") > f.world.index("run helmfile") {
		t.Errorf("order = %v", f.world.changes)
	}
}
