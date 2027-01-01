package join_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	limitsEnv = "PLATFORM_EGRESS_PORT_LIMITS"
	// w2Limits are what an installation of the Platform and w2 limits, and
	// joinedLimits what it limits once w3 is in it too.
	w2Limits     = `[{"cidr":"198.51.100.1/32","ports":[80,443,4222]},{"cidr":"192.0.2.20/32","ports":[80,443]}]`
	joinedLimits = `[{"cidr":"198.51.100.1/32","ports":[80,443,4222]},{"cidr":"192.0.2.20/32","ports":[80,443]},{"cidr":"192.0.2.10/32","ports":[80,443]}]`
)

// orchestratorValues merges the layers of the orchestrator's values as helm
// does.
func orchestratorValues(env map[string]string) (map[string]any, error) {
	merged := map[string]any{}
	for _, layer := range []string{"MINERVA_BASE_VALUES_DIR", "MINERVA_VALUES_DIR", "MINERVA_GENERATED_VALUES_DIR",
		"MINERVA_CLUSTER_VALUES_DIR", "MINERVA_BOOTSTRAP_VALUES_DIR"} {
		raw, err := os.ReadFile(filepath.Join(env[layer], "orchestrator.yaml"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var values map[string]any
		if err := yaml.Unmarshal(raw, &values); err != nil {
			return nil, err
		}
		mergeValues(merged, values)
	}
	return merged, nil
}

func mergeValues(into, from map[string]any) {
	for k, v := range from {
		inner, isMap := v.(map[string]any)
		if existing, ok := into[k].(map[string]any); ok && isMap {
			mergeValues(existing, inner)
			continue
		}
		into[k] = v
	}
}

// renderOrchestrator is what the fake helmfile renders: the env that the chart
// takes from these values.
func renderOrchestrator(env map[string]string) (*unstructured.Unstructured, error) {
	values, err := orchestratorValues(env)
	if err != nil {
		return nil, err
	}
	text := func(path ...string) string { return clustervalues.StringValue(values, path...) }
	vars := []any{
		map[string]any{"name": "PLATFORM_APPS_BASE_DOMAIN", "value": text("config", "appsBaseDomain")},
		map[string]any{"name": "ORCHESTRATOR_HYDRA_CLIENT_ID", "value": text("notification", "hydraClientID")},
		map[string]any{"name": "POD_NAMESPACE", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.namespace"}}},
	}
	if config, ok := values["config"].(map[string]any); ok {
		if limits, ok := config["egressPortLimits"].([]any); ok && len(limits) > 0 {
			raw, err := json.Marshal(limits)
			if err != nil {
				return nil, err
			}
			vars = append(vars, map[string]any{"name": limitsEnv, "value": string(raw)})
		}
	}
	d := deployment(platformDeployment{"paas-system", "orchestrator", "orchestrator"})
	containers := []any{map[string]any{"name": "orchestrator", "image": "orchestrator:" + text("image", "tag"), "env": vars}}
	if err := unstructured.SetNestedSlice(d.Object, containers, "spec", "template", "spec", "containers"); err != nil {
		return nil, err
	}
	return d, nil
}

// connectedCluster is a cluster joined before, as a join leaves one.
type connectedCluster struct {
	cfg     clusterconfig.Config
	cluster *fakeCluster
}

func (f *fixture) layerEnv(dir string) map[string]string {
	at := func(parts ...string) string { return filepath.Join(append([]string{f.cfg.ValuesDir}, parts...)...) }
	return map[string]string{
		"MINERVA_BASE_VALUES_DIR": at("base"), "MINERVA_VALUES_DIR": at("shared"),
		"MINERVA_GENERATED_VALUES_DIR": at(dir, "generated"),
		"MINERVA_CLUSTER_VALUES_DIR":   at(dir, "values"), "MINERVA_BOOTSTRAP_VALUES_DIR": at(dir, "bootstrap"),
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// addConnected registers w2, with its files in the values directory and a live
// orchestrator that limits the addresses known without w3.
func (f *fixture) addConnected(t *testing.T) *connectedCluster {
	t.Helper()
	addresses := clusterconfig.PublicAddresses{List: []string{"192.0.2.20"}}
	url := "https://w2.from-the-platform.test:6443"
	cluster := newFakeCluster(f.world, "w2", "https://api-w2.platform.test:6443")
	cfg := clusterconfig.Config{
		ID: "w2", Arch: "amd64", Domain: "tenants.test", Distribution: clusterconfig.DistributionExisting,
		KubeconfigFile: filepath.Join(filepath.Dir(f.cfg.ValuesDir), "w2.kubeconfig"), APIServerURL: url,
		PublicAddresses: addresses, ValuesDir: f.cfg.ValuesDir, Platform: f.cfg.Platform,
	}
	f.registered = append(f.registered, &projectv1.ClusterInfo{ClusterId: "w2", Arch: "amd64", State: "ACTIVE",
		ApiServerUrl: url, OidcIssuer: cluster.issuer, JwksUrl: clustervalues.JWKSURL(url)})
	if err := clustervalues.WriteConnection(f.cfg.ValuesDir, "w2", clustervalues.Connection{
		APIServerURL: url, CAData: testCA(t), PublicAddresses: addresses, TenantDomain: "tenants.test",
		Distribution: clusterconfig.DistributionExisting,
	}); err != nil {
		t.Fatal(err)
	}
	input := clustervalues.FromConfig(cfg)
	input.EgressPortLimits = []clustervalues.EgressPortLimit{
		{CIDR: "198.51.100.1/32", Ports: []int{80, 443, 4222}}, {CIDR: "192.0.2.20/32", Ports: []int{80, 443}},
	}
	files, err := clustervalues.Render(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := clustervalues.WriteGenerated(f.cfg.ValuesDir, "w2", files); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.cfg.ValuesDir, "w2", "bootstrap", "orchestrator.yaml"), "notification:\n  hydraClientID: w2-client\n")
	live, err := renderOrchestrator(f.layerEnv("w2"))
	if err != nil {
		t.Fatal(err)
	}
	cluster.objects[key("Deployment", "paas-system", "orchestrator")] = live
	f.opts.Connected = append(f.opts.Connected, cfg.Connected())
	f.connected[cfg.KubeconfigFile] = cluster
	return &connectedCluster{cfg: cfg, cluster: cluster}
}

// editLiveEnv changes one env var of a live orchestrator.
func editLiveEnv(t *testing.T, c *fakeCluster, name string, edit func(string) string) {
	t.Helper()
	live := c.objects[key("Deployment", "paas-system", "orchestrator")]
	containers, _, _ := unstructured.NestedSlice(live.Object, "spec", "template", "spec", "containers")
	for _, raw := range containers[0].(map[string]any)["env"].([]any) {
		if v := raw.(map[string]any); v["name"] == name {
			v["value"] = edit(v["value"].(string))
		}
	}
	if err := unstructured.SetNestedSlice(live.Object, containers, "spec", "template", "spec", "containers"); err != nil {
		t.Fatal(err)
	}
}

func liveEnv(t *testing.T, c *fakeCluster, name string) string {
	t.Helper()
	var value string
	editLiveEnv(t, c, name, func(v string) string { value = v; return v })
	return value
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(got), &a); err != nil {
		t.Fatalf("%q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Errorf("limits = %s, want %s", got, want)
	}
}

// refused fails unless the guard refuses the run and nothing changed anywhere.
func (f *fixture) refused(t *testing.T, guard string, contains ...string) {
	t.Helper()
	result := f.run()
	c := checkNamed(t, result, guard)
	if c.Status != preflight.StatusFail {
		t.Fatalf("%s = %+v, want a refusal\n%+v", guard, c, result.Checks)
	}
	for _, s := range contains {
		if !strings.Contains(c.Detail, s) {
			t.Errorf("%s does not say %q: %s", guard, s, c.Detail)
		}
	}
	if len(f.world.changes) > 0 {
		t.Errorf("a refused join changed something: %v", f.world.changes)
	}
}

func TestRun_UpdatesTheOrchestratorOfEachClusterJoinedBefore(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)

	result := f.run()

	if err := result.Err(); err != nil {
		t.Fatalf("Err = %v\n%+v\n%s", err, result.Checks, f.log.String())
	}
	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), joinedLimits)
	var synced []join.Command
	for _, c := range f.commands {
		if c.Env["KUBECONFIG"] == w2.cfg.KubeconfigFile {
			synced = append(synced, c)
		}
	}
	if len(synced) != 1 {
		t.Fatalf("commands on w2 = %+v, want one sync", synced)
	}
	args := strings.Join(synced[0].Args, " ")
	if !strings.Contains(args, "workload-cluster.yaml.gotmpl") || !strings.HasSuffix(args, "-l name=orchestrator sync") {
		t.Errorf("args = %s", args)
	}
	for name, value := range f.layerEnv("w2") {
		if synced[0].Env[name] != value {
			t.Errorf("%s = %q, want %q", name, synced[0].Env[name], value)
		}
	}
	// The new cluster is on the Platform before the others learn its address.
	if platform, other := f.world.index("platform-cluster"), f.world.index("run w2 sync"); platform < 0 || other < platform {
		t.Errorf("changes = %v", f.world.changes)
	}

	again := f.run()
	if err := again.Err(); err != nil {
		t.Errorf("the second run: %v\n%+v", err, again.Checks)
	}
}

func TestRun_WantsTheConfigFileOfEveryClusterJoinedBefore(t *testing.T) {
	f := newFixture(t)
	f.addConnected(t)
	f.opts.Connected = nil

	f.refused(t, "guard.connected-clusters", "w2", "--connected-config")
}

func TestRun_RefusesAConfigFileThatDoesNotFit(t *testing.T) {
	tests := map[string]struct {
		change func(f *fixture, w2 *connectedCluster)
		want   string
	}{
		"not registered": {func(f *fixture, w2 *connectedCluster) {
			other := w2.cfg.Connected()
			other.ID = "w9"
			f.opts.Connected = append(f.opts.Connected, other)
		}, "w9"},
		"the joining one": {func(f *fixture, _ *connectedCluster) {
			f.opts.Connected = append(f.opts.Connected, f.cfg.Connected())
		}, "w3"},
		"given twice": {func(f *fixture, w2 *connectedCluster) {
			f.opts.Connected = append(f.opts.Connected, w2.cfg.Connected())
		}, "twice"},
		"another apiserver": {func(f *fixture, _ *connectedCluster) {
			f.opts.Connected[0].APIServerURL = "https://elsewhere.test:6443"
		}, "apiServerURL"},
		"stale addresses": {func(f *fixture, _ *connectedCluster) {
			f.opts.Connected[0].PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.99"}}
		}, "publicAddresses"},
		"another values directory": {func(f *fixture, _ *connectedCluster) {
			f.opts.Connected[0].ValuesDir = "/elsewhere"
		}, "valuesDir"},
		"another architecture": {func(f *fixture, _ *connectedCluster) {
			f.opts.Connected[0].Arch = "arm64"
		}, "arch"},
		"k3s": {func(f *fixture, _ *connectedCluster) {
			f.opts.Connected[0].Distribution = clusterconfig.DistributionK3s
		}, "distribution"},
		"a kubeconfig of another cluster": {func(_ *fixture, w2 *connectedCluster) {
			w2.cluster.issuer = "https://someone-else.test"
		}, "issuer"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			w2 := f.addConnected(t)
			tt.change(f, w2)

			f.refused(t, "guard.connected-clusters", tt.want)
		})
	}
}

// A cluster wired by hand keeps its client id where helmfile does not read it:
// applying would stop its notifications and audit events.
func TestRun_RefusesToChangeMoreThanTheLimitsOfAnOrchestrator(t *testing.T) {
	f := newFixture(t)
	f.addConnected(t)
	if err := os.Remove(filepath.Join(f.cfg.ValuesDir, "w2", "bootstrap", "orchestrator.yaml")); err != nil {
		t.Fatal(err)
	}

	f.refused(t, "guard.orchestrators", "w2", "ORCHESTRATOR_HYDRA_CLIENT_ID")

	// The values are not echoed: an env value may hold a credential.
	if detail := checkNamed(t, f.run(), "guard.orchestrators").Detail; strings.Contains(detail, "w2-client") {
		t.Errorf("detail = %s", detail)
	}
}

func TestRun_RefusesAnImageThatDiffersFromTheLiveOne(t *testing.T) {
	f := newFixture(t)
	f.addConnected(t)
	writeFile(t, filepath.Join(f.cfg.ValuesDir, "w2", "values", "orchestrator.yaml"), "image:\n  tag: older\n")

	f.refused(t, "guard.orchestrators", "image")
}

// An apiserver fills in fields that a rendered manifest leaves out.
func TestRun_TakesTheApiserversDefaultsForTheSame(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)
	live := w2.cluster.objects[key("Deployment", "paas-system", "orchestrator")]
	containers, _, _ := unstructured.NestedSlice(live.Object, "spec", "template", "spec", "containers")
	for _, raw := range containers[0].(map[string]any)["env"].([]any) {
		if from, ok := raw.(map[string]any)["valueFrom"].(map[string]any); ok {
			from["fieldRef"].(map[string]any)["apiVersion"] = "v1"
		}
	}
	if err := unstructured.SetNestedSlice(live.Object, containers, "spec", "template", "spec", "containers"); err != nil {
		t.Fatal(err)
	}

	if err := f.run().Err(); err != nil {
		t.Fatalf("Err = %v\n%s", err, f.log.String())
	}
}

// A layer above the generated one would keep the old limits, on the joining
// cluster too.
func TestRun_RefusesALayerThatOverridesTheGeneratedLimits(t *testing.T) {
	for _, dir := range []string{"w2/values", "w2/bootstrap", "w3/values"} {
		t.Run(dir, func(t *testing.T) {
			f := newFixture(t)
			f.addConnected(t)
			path := filepath.Join(f.cfg.ValuesDir, dir, "orchestrator.yaml")
			content := "config:\n  egressPortLimits: []\n"
			if dir == "w2/bootstrap" {
				content += "notification:\n  hydraClientID: w2-client\n"
			}
			writeFile(t, path, content)

			f.refused(t, "guard.orchestrators", path, "egressPortLimits")
		})
	}
}

// Without its limit an address is open on every port again.
func TestRun_RefusesToLiftALiveLimit(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)
	editLiveEnv(t, w2.cluster, limitsEnv, func(v string) string {
		return strings.TrimSuffix(v, "]") + `,{"cidr":"203.0.113.7/32","ports":[443]}]`
	})

	f.refused(t, "guard.orchestrators", "203.0.113.7/32")
}

// A selector that matches no release leaves helmfile successful and the
// cluster as it was.
func TestRun_FailsWhenTheLimitsDidNotChange(t *testing.T) {
	f := newFixture(t)
	f.addConnected(t)
	f.syncIgnored = true

	result := f.run()

	if c := checkNamed(t, result, "existing-clusters"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, limitsEnv) {
		t.Errorf("existing-clusters = %+v", c)
	}
}

func TestRun_ARerunFinishesAfterAClusterFailed(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)
	f.fail["name=orchestrator sync"] = errors.New("release orchestrator failed")

	if c := checkNamed(t, f.run(), "existing-clusters"); c.Status != preflight.StatusFail || !strings.Contains(c.Detail, "w2") {
		t.Fatalf("existing-clusters = %+v", c)
	}

	delete(f.fail, "name=orchestrator sync")
	if err := f.run().Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), joinedLimits)
}

func TestRun_TheGuardRendersWithoutWritingTheValuesDirectory(t *testing.T) {
	f := newFixture(t)
	f.addConnected(t)
	generated := filepath.Join(f.cfg.ValuesDir, "w2", "generated", "orchestrator.yaml")
	before, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	// Stops the run before anything is changed.
	f.deps.Preflight = func(context.Context) preflight.Report {
		return preflight.Report{{Name: "cluster.trust", Status: preflight.StatusFail, Detail: "no"}}
	}

	f.run()

	after, err := os.ReadFile(generated)
	if err != nil || !slices.Equal(before, after) {
		t.Errorf("a guard rewrote %s: %v", generated, err)
	}
}

// sharedPlatform makes "default" run workloads: the Platform's cluster has an
// orchestrator of its own, installed without limits.
func (f *fixture) sharedPlatform(t *testing.T) {
	t.Helper()
	runs := true
	f.opts.DefaultRunsWorkloads = &runs
	writeFile(t, filepath.Join(f.cfg.ValuesDir, "platform", "values", "orchestrator.yaml"),
		"config:\n  appsBaseDomain: default.apps.platform.test\n")
	live, err := renderOrchestrator(f.layerEnv("platform"))
	if err != nil {
		t.Fatal(err)
	}
	f.platform.objects[key("Deployment", "paas-system", "orchestrator")] = live
	f.platformCA = testCA(t)
	f.platform.objects[key("ConfigMap", "iam", "kube-root-ca.crt")] = &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"namespace": "iam", "name": "kube-root-ca.crt"},
		"data":     map[string]any{"ca.crt": f.platformCA},
	}}
}

func TestRun_LimitsTheTenantsOfASharedPlatformCluster(t *testing.T) {
	f := newFixture(t)
	f.sharedPlatform(t)

	result := f.run()

	if err := result.Err(); err != nil {
		t.Fatalf("Err = %v\n%+v\n%s", err, result.Checks, f.log.String())
	}
	sameJSON(t, liveEnv(t, f.platform, limitsEnv),
		`[{"cidr":"198.51.100.1/32","ports":[80,443,4222]},{"cidr":"192.0.2.10/32","ports":[80,443]}]`)
	command, _, ran := f.command("name=orchestrator sync")
	if !ran || !strings.Contains(strings.Join(command.Args, " "), "deploy/helmfile/helmfile.yaml.gotmpl") ||
		command.Env["KUBECONFIG"] != f.cfg.Platform.KubeconfigFile {
		t.Fatalf("command = %+v, %v", command, ran)
	}
	for name, value := range f.layerEnv("platform") {
		if command.Env[name] != value {
			t.Errorf("%s = %q, want %q", name, command.Env[name], value)
		}
	}
	// The step must not replace the Platform's generated layer with its own.
	for _, release := range []string{"project-admin", "iam-admin", "orchestrator"} {
		if _, err := os.Stat(filepath.Join(f.cfg.ValuesDir, "platform", "generated", release+".yaml")); err != nil {
			t.Error(err)
		}
	}
	bundle, _, _ := unstructured.NestedString(f.platform.objects[key("ConfigMap", "iam", "cluster-ca")].Object, "data", "ca.crt")
	if want := f.platformCA + f.target.ca; bundle != want {
		t.Errorf("cluster-ca =\n%s\nwant\n%s", bundle, want)
	}

	if err := f.run().Err(); err != nil {
		t.Errorf("the second run: %v", err)
	}
}

func TestRun_RefusesASharedPlatformWithoutItsOrchestrator(t *testing.T) {
	f := newFixture(t)
	f.sharedPlatform(t)
	delete(f.platform.objects, key("Deployment", "paas-system", "orchestrator"))

	f.refused(t, "guard.orchestrators", "default", "orchestrator")
}

func TestRun_RefusesToChangeMoreOfASharedPlatformsOrchestrator(t *testing.T) {
	f := newFixture(t)
	f.sharedPlatform(t)
	editLiveEnv(t, f.platform, "PLATFORM_APPS_BASE_DOMAIN", func(string) string { return "set-by-hand.test" })

	f.refused(t, "guard.orchestrators", "default", "PLATFORM_APPS_BASE_DOMAIN")
}
