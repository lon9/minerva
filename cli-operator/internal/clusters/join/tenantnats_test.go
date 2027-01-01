package join_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
)

const natsNamespace = "nats-tenant"

// natsObjects is what the fake helmfile renders of nats-tenant: what the chart takes from the
// layers of the NATS cluster's values.
func natsObjects(t *testing.T, env map[string]string) []*unstructured.Unstructured {
	t.Helper()
	merged := map[string]any{}
	for _, layer := range []string{"MINERVA_BASE_VALUES_DIR", "MINERVA_VALUES_DIR", "MINERVA_GENERATED_VALUES_DIR",
		"MINERVA_CLUSTER_VALUES_DIR", "MINERVA_BOOTSTRAP_VALUES_DIR"} {
		raw, err := os.ReadFile(filepath.Join(env[layer], "nats-tenant.yaml"))
		if err != nil {
			continue
		}
		var values map[string]any
		if err := yaml.Unmarshal(raw, &values); err != nil {
			t.Fatal(err)
		}
		mergeValues(merged, values)
	}
	policy, _ := merged["networkPolicy"].(map[string]any)
	peers, _ := policy["clientFrom"].([]any)
	peers = slices.Clone(peers)
	cidrs, _ := policy["clusterClientCIDRs"].([]any)
	for _, cidr := range cidrs {
		peers = append(peers, map[string]any{"ipBlock": map[string]any{"cidr": cidr}})
	}
	image, _ := merged["image"].(string)
	meta := func() map[string]any { return map[string]any{"namespace": natsNamespace, "name": natsNamespace} }
	return []*unstructured.Unstructured{
		{Object: map[string]any{"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": meta(), "spec": map[string]any{
			"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "nats", "image": "nats:" + image}}}}}}},
		{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta(), "data": map[string]any{"nats.conf": "port: 4222"}}},
		{Object: map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": meta(), "spec": map[string]any{
			"ingress": []any{map[string]any{"from": peers, "ports": []any{map[string]any{"protocol": "TCP", "port": int64(4222)}}}}}}},
	}
}

type natsFixture struct {
	cluster    *fakeCluster
	kubeconfig string
}

// addNATS gives the installation a Tenant NATS cluster of its own, installed with the Platform's
// address alone and an operator's own entry.
func (f *fixture) addNATS(t *testing.T) *natsFixture {
	t.Helper()
	n := &natsFixture{kubeconfig: filepath.Join(filepath.Dir(f.cfg.ValuesDir), "nats.kubeconfig"),
		cluster: newFakeCluster(f.world, "nats", "https://api-nats.platform.test:6443")}
	f.cfg.Platform.NATS = &clusterconfig.DataCluster{
		PublicAddresses: clusterconfig.PublicAddresses{List: []string{"198.51.100.30"}}, KubeconfigFile: n.kubeconfig}
	writeFile(t, filepath.Join(f.cfg.ValuesDir, "nats", "values", "nats-tenant.yaml"),
		"networkPolicy:\n  clientFrom:\n    - ipBlock: {cidr: 10.0.0.9/32}\n")
	writeFile(t, filepath.Join(f.cfg.ValuesDir, "nats", "generated", "nats-tenant.yaml"),
		"networkPolicy:\n  clusterClientCIDRs: [198.51.100.1/32]\n")
	n.install(t, f.natsEnv())
	f.connected[n.kubeconfig] = n.cluster

	outputBefore, runBefore := f.deps.Output, f.deps.Run
	f.deps.Output = func(ctx context.Context, command join.Command) ([]byte, error) {
		if command.Name == "helmfile" && slices.Contains(command.Args, "name=nats-tenant") {
			var out bytes.Buffer
			for _, o := range natsObjects(t, command.Env) {
				raw, err := yaml.Marshal(o.Object)
				if err != nil {
					return nil, err
				}
				out.WriteString("---\n")
				out.Write(raw)
			}
			return out.Bytes(), nil
		}
		return outputBefore(ctx, command)
	}
	f.deps.Run = func(ctx context.Context, command join.Command) error {
		if slices.Contains(command.Args, "name=nats-tenant") {
			f.commands, f.stdins = append(f.commands, command), append(f.stdins, "")
			f.world.record("run nats sync")
			n.install(t, command.Env)
			return nil
		}
		return runBefore(ctx, command)
	}
	return n
}

func (f *fixture) natsEnv() map[string]string { return f.layerEnv("nats") }

func (n *natsFixture) install(t *testing.T, env map[string]string) {
	t.Helper()
	for _, o := range natsObjects(t, env) {
		n.cluster.objects[key(o.GetKind(), o.GetNamespace(), o.GetName())] = o
	}
}

// admitted are the CIDRs the client port of the running NetworkPolicy takes.
func (n *natsFixture) admitted(t *testing.T) []string {
	t.Helper()
	policy := n.cluster.objects[key("NetworkPolicy", natsNamespace, natsNamespace)]
	ingress, _, _ := unstructured.NestedSlice(policy.Object, "spec", "ingress")
	var out []string
	for _, peer := range ingress[0].(map[string]any)["from"].([]any) {
		cidr, _, _ := unstructured.NestedString(peer.(map[string]any), "ipBlock", "cidr")
		out = append(out, cidr)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestRun_AdmitsTheClusterToTheDedicatedNATSCluster(t *testing.T) {
	f := newFixture(t)
	n := f.addNATS(t)

	result := f.run()

	if err := result.Err(); err != nil {
		t.Fatalf("Err = %v\n%+v\n%s", err, result.Checks, f.log.String())
	}
	want := []string{"10.0.0.9/32", "192.0.2.10/32", "198.51.100.1/32"}
	if got := n.admitted(t); !slices.Equal(got, want) {
		t.Errorf("admitted = %v, want %v", got, want)
	}
	command, _, ok := f.command("name=nats-tenant")
	if !ok || command.Env["KUBECONFIG"] != n.kubeconfig ||
		!strings.Contains(strings.Join(command.Args, " "), "nats-cluster.yaml.gotmpl") {
		t.Errorf("command = %+v", command)
	}
	again := f.run()
	if err := again.Err(); err != nil {
		t.Errorf("the second run: %v\n%+v", err, again.Checks)
	}
}

func TestRun_WantsTheKubeconfigOfTheNATSCluster(t *testing.T) {
	f := newFixture(t)
	f.addNATS(t)
	f.cfg.Platform.NATS.KubeconfigFile = ""

	f.refused(t, "guard.tenant-nats", "platform.nats.kubeconfigFile")
}

// A sync from a values directory that is behind the installation would restart NATS and cut
// every tenant's connection.
func TestRun_RefusesToChangeMoreThanTheNetworkPolicyOfNATS(t *testing.T) {
	f := newFixture(t)
	f.addNATS(t)
	writeFile(t, filepath.Join(f.cfg.ValuesDir, "nats", "bootstrap", "nats-tenant.yaml"), "image: newer\n")

	f.refused(t, "guard.tenant-nats", "nats: image")
}

func TestRun_RefusesToDropAPeerThatNATSAdmitsNow(t *testing.T) {
	f := newFixture(t)
	f.addNATS(t)
	if err := os.Remove(filepath.Join(f.cfg.ValuesDir, "nats", "values", "nats-tenant.yaml")); err != nil {
		t.Fatal(err)
	}

	f.refused(t, "guard.tenant-nats", "10.0.0.9/32")
}

func TestRemove_TakesTheClusterOutOfTheDedicatedNATSCluster(t *testing.T) {
	f := newFixture(t)
	n := f.addNATS(t)
	r := removalOf(t, f)
	if got := n.admitted(t); !slices.Contains(got, "192.0.2.10/32") {
		t.Fatalf("the join did not admit w3: %v", got)
	}
	r.opts.NATSKubeconfig = n.kubeconfig

	r.removed(t)

	if got, want := n.admitted(t), []string{"10.0.0.9/32", "198.51.100.1/32"}; !slices.Equal(got, want) {
		t.Errorf("admitted = %v, want %v", got, want)
	}
}

func TestRemove_WantsTheKubeconfigOfTheNATSCluster(t *testing.T) {
	f := newFixture(t)
	f.addNATS(t)
	r := removalOf(t, f)

	r.refusedBy(t, "guard.tenant-nats", "--nats-kubeconfig")
}
