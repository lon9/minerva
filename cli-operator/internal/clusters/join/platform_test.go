package join_test

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func (f *fixture) passed(t *testing.T) {
	t.Helper()
	for _, c := range f.run().Checks {
		if c.Status == preflight.StatusFail {
			t.Fatalf("%s: %s\n%s", c.Name, c.Detail, f.log.String())
		}
	}
}

func (f *fixture) platformCommand(t *testing.T) (map[string]string, []string) {
	t.Helper()
	command, _, ran := f.command("platform-cluster")
	if !ran {
		t.Fatalf("the Platform's helmfile did not run: %s", f.log.String())
	}
	return command.Env, command.Args
}

func TestRun_AppliesOnlyTheReleasesThatHoldTheClusters(t *testing.T) {
	f := newFixture(t)

	f.passed(t)

	env, args := f.platformCommand(t)
	var selected []string
	for i, arg := range args {
		if arg == "-l" {
			selected = append(selected, strings.TrimPrefix(args[i+1], "name="))
		}
	}
	slices.Sort(selected)
	want := []string{"application-admin", "application-webhook", "build-admin", "config-admin", "database-admin",
		"function", "iam-admin", "kv-admin", "project-admin", "release-admin", "routing-admin", "workloadobs-admin", "workspace-admin"}
	if !slices.Equal(selected, want) || args[len(args)-1] != "sync" {
		t.Errorf("args = %v", args)
	}
	for name, value := range map[string]string{
		"KUBECONFIG":                   f.cfg.Platform.KubeconfigFile,
		"MINERVA_BASE_VALUES_DIR":      filepath.Join(f.cfg.ValuesDir, "base"),
		"MINERVA_VALUES_DIR":           filepath.Join(f.cfg.ValuesDir, "shared"),
		"MINERVA_GENERATED_VALUES_DIR": filepath.Join(f.cfg.ValuesDir, "platform", "generated"),
		"MINERVA_CLUSTER_VALUES_DIR":   filepath.Join(f.cfg.ValuesDir, "platform", "values"),
		"MINERVA_BOOTSTRAP_VALUES_DIR": filepath.Join(f.cfg.ValuesDir, "platform", "bootstrap"),
	} {
		if env[name] != value {
			t.Errorf("%s = %q, want %q", name, env[name], value)
		}
	}
	connection, err := os.ReadFile(filepath.Join(f.cfg.ValuesDir, "w3", "connection.yaml"))
	if err != nil || !strings.Contains(string(connection), "apiServerURL: "+f.cfg.APIServerURL) {
		t.Errorf("connection.yaml = %s, %v", connection, err)
	}
}

// The Pods mount the Secrets and the ConfigMap, so they come before the
// releases. The services read them again while they run: nothing is restarted
// for them, and join waits until every replica reports the kubeconfigs it
// delivered.
func TestRun_DeliversTheConnectionsAndWaitsForTheServicesToLoadThem(t *testing.T) {
	f := newFixture(t)
	f.sharedPlatform(t)

	f.passed(t)

	for _, s := range platformDeployments(t) {
		if s.name == "project-admin" || s.name == "iam-admin" {
			continue
		}
		kubeconfig := f.platform.secretValue(t, s.namespace, "kube-clusters", "w3.kubeconfig")
		if !strings.Contains(kubeconfig, f.cfg.APIServerURL) {
			t.Errorf("%s: kubeconfig = %s", s.namespace, kubeconfig)
		}
		secret := f.platform.objects[key("Secret", s.namespace, "kube-clusters")]
		// Server-side apply cannot remove what was given as stringData.
		if _, used := secret.Object["stringData"]; used {
			t.Errorf("%s: the Secret uses stringData", s.namespace)
		}
		if _, found, _ := unstructured.NestedString(f.platform.objects[key("Deployment", s.namespace, s.name)].Object,
			"spec", "template", "metadata", "annotations", "minerva.io/cluster-connections"); found {
			t.Errorf("%s/%s is restarted for the new connections", s.namespace, s.name)
		}
	}
	bundle, _, _ := unstructured.NestedString(f.platform.objects[key("ConfigMap", "iam", "cluster-ca")].Object, "data", "ca.crt")
	if !strings.Contains(bundle, strings.TrimSpace(f.target.ca)) {
		t.Errorf("cluster-ca = %q", bundle)
	}
	if f.world.index("platform apply ConfigMap/iam/cluster-ca") > f.world.index("platform-cluster") {
		t.Errorf("order = %v", f.world.changes)
	}
	if len(f.awaited) != 1 {
		t.Fatalf("waited %d times for the services to load the connections, want once: %v", len(f.awaited), f.awaited)
	}
	got := f.awaited[0]
	if len(got.services) != 11 {
		t.Errorf("waited for %d services, want the 11 that build a client per cluster: %v", len(got.services), got.services)
	}
	w3 := f.platform.secretValue(t, "application", "kube-clusters", "w3.kubeconfig")
	if got.want["w3"] != verify.Fingerprint(w3) || len(got.want) != 2 || got.want["default"] == "" {
		t.Errorf("wanted connections = %v, want default and the fingerprint of w3's kubeconfig", got.want)
	}
}

func TestRun_FailsIfTheServicesDoNotLoadTheConnections(t *testing.T) {
	f := newFixture(t)
	f.awaitErr = errors.New("application-admin-a does not hold the current kubeconfig of w3")

	f.failsAt(t, "platform")

	if c := checkNamed(t, f.run(), "platform"); !strings.Contains(c.Detail, "does not hold the current kubeconfig of w3") {
		t.Errorf("platform = %+v", c)
	}
}

// An override above the generated layer leaves project-admin with the old
// list: the step must see that the cluster is not registered.
func TestRun_FailsIfTheClusterIsNotRegisteredAfterTheRollout(t *testing.T) {
	f := newFixture(t)
	list := f.deps.ListClusters
	f.deps.ListClusters = func(ctx context.Context) ([]*projectv1.ClusterInfo, error) {
		_, err := list(ctx)
		return f.registered, err
	}

	result := f.run()

	if c := checkNamed(t, result, "platform"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "w3 is not registered") {
		t.Fatalf("platform = %+v", c)
	}
}

func TestRun_AFailedPlatformHelmfileIsFinishedByARerun(t *testing.T) {
	f := newFixture(t)
	f.fail["platform-cluster"] = errors.New("release iam-admin failed")

	first := f.run()

	if c := checkNamed(t, first, "platform"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "release iam-admin failed") {
		t.Fatalf("platform = %+v", c)
	}
	delete(f.fail, "platform-cluster")
	f.passed(t)
}

func TestRun_AFailedRolloutNamesTheDeployment(t *testing.T) {
	f := newFixture(t)
	f.platform.notReady["Deployment/build/build-admin"] = true

	result := f.run()

	if c := checkNamed(t, result, "platform"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "build-admin") {
		t.Fatalf("platform = %+v", c)
	}
}

func liveKubeconfig(server, tokenFile string) map[string]any {
	doc := "apiVersion: v1\nkind: Config\ncurrent-context: c\n" +
		"clusters: [{name: c, cluster: {server: \"" + server + "\"}}]\n" +
		"users: [{name: u, user: {tokenFile: \"" + tokenFile + "\"}}]\n" +
		"contexts: [{name: c, context: {cluster: c, user: u}}]\n"
	return map[string]any{"apiVersion": "v1", "kind": "Secret", "data": map[string]any{
		"w3.kubeconfig": base64.StdEncoding.EncodeToString([]byte(doc)),
	}}
}

// What join renders replaces what the services connect with, so it must not
// take away or move a connection that is live.
func TestRun_RefusesToCutAServiceOffALiveConnection(t *testing.T) {
	const token = "/var/run/secrets/minerva-workload/w3/token"
	url := "https://w3.from-the-platform.test:6443"
	secretKey := key("Secret", "release", "kube-clusters")
	for name, tt := range map[string]struct {
		breakIt func(*fixture)
		check   string
		want    string
	}{
		"a connection join does not know": {func(f *fixture) {
			live := liveKubeconfig(url, token)
			live["data"].(map[string]any)["w9.kubeconfig"] = "eA=="
			f.platform.objects[secretKey] = &unstructured.Unstructured{Object: live}
		}, "guard.platform-connections", "w9.kubeconfig"},
		"the connection to default": {func(f *fixture) {
			live := liveKubeconfig(url, token)
			live["data"].(map[string]any)["default.kubeconfig"] = "eA=="
			f.platform.objects[secretKey] = &unstructured.Unstructured{Object: live}
		}, "guard.platform-connections", "default.kubeconfig"},
		"another credential": {func(f *fixture) {
			f.platform.objects[secretKey] = &unstructured.Unstructured{Object: liveKubeconfig(url, "/var/run/renewed/w3")}
		}, "guard.platform-connections", "/var/run/renewed/w3"},
		"another apiserver": {func(f *fixture) {
			f.platform.objects[secretKey] = &unstructured.Unstructured{Object: liveKubeconfig("https://elsewhere.test", token)}
		}, "guard.platform-connections", "https://elsewhere.test"},
		"another audience": {func(f *fixture) {
			d := f.platform.objects[key("Deployment", "release", "release-admin")]
			if err := unstructured.SetNestedSlice(d.Object, []any{map[string]any{"name": "workload-token", "projected": map[string]any{
				"sources": []any{map[string]any{"serviceAccountToken": map[string]any{"audience": "mine-w3", "path": "w3/token"}}},
			}}}, "spec", "template", "spec", "volumes"); err != nil {
				panic(err)
			}
		}, "guard.platform-connections", "mine-w3"},
		"a release that is not installed": {func(f *fixture) {
			delete(f.platform.objects, key("Deployment", "config", "config-admin"))
		}, "guard.platform-connections", "config-admin"},
		"an override above the generated values": {func(f *fixture) {
			path := filepath.Join(f.cfg.ValuesDir, "platform", "values", "project-admin.yaml")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				panic(err)
			}
			if err := os.WriteFile(path, []byte("clusters: []\n"), 0o644); err != nil {
				panic(err)
			}
		}, "guard.platform-layers", "clusters overrides"},
		"no audience prefix": {func(f *fixture) { f.opts.AudiencePrefix = "" }, "guard.platform-connections", "audience"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			tt.breakIt(f)

			result := f.run()

			if c := checkNamed(t, result, tt.check); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, tt.want) {
				t.Fatalf("%s = %+v, want it to name %q", tt.check, c, tt.want)
			}
			if len(f.world.changes) > 0 {
				t.Errorf("changed %v", f.world.changes)
			}
		})
	}
}

func TestRun_KeepsALiveConnectionAsItIs(t *testing.T) {
	f := newFixture(t)
	f.platform.objects[key("Secret", "release", "kube-clusters")] = &unstructured.Unstructured{
		Object: liveKubeconfig("https://w3.from-the-platform.test:6443", "/var/run/secrets/minerva-workload/w3/token")}

	f.passed(t)
}

// The network must allow the URL the Platform will use, not the operator's.
func TestRun_AdmitsTheURLThePlatformConnectsTo(t *testing.T) {
	f := newFixture(t)

	f.run()

	if want := "platform -> cluster:w3  tcp w3.from-the-platform.test:6443"; !strings.Contains(f.log.String(), want) {
		t.Errorf("log lacks %q:\n%s", want, f.log.String())
	}
}

func TestRun_ReservedIDsAreListedBesideTheJoinedClusters(t *testing.T) {
	// Arrange
	f := newFixture(t)
	f.opts.ReservedIDs = []string{"w9", "w5"}

	// Act
	f.passed(t)

	// Assert
	generated, err := os.ReadFile(filepath.Join(f.cfg.ValuesDir, "platform", "generated", "application-admin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		KubeClusters struct {
			TokenClusterIDs []string `yaml:"tokenClusterIDs"`
		} `yaml:"kubeClusters"`
	}
	if err := yaml.Unmarshal(generated, &values); err != nil {
		t.Fatal(err)
	}
	got := values.KubeClusters.TokenClusterIDs
	for _, id := range []string{"w3", "w5", "w9"} {
		if !slices.Contains(got, id) {
			t.Errorf("tokenClusterIDs = %v, want %s in it", got, id)
		}
	}
}
