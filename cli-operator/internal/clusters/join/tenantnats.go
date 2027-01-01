package join

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
)

// A dedicated Tenant NATS cluster admits the nodes of the Platform and of the
// workload clusters only, so join and remove change its NetworkPolicy. Like the
// orchestrators, its release is applied only where nothing but that would
// change: a sync from a values directory behind the installation would restart
// NATS under every tenant.

const (
	natsHelmfile  = "deploy/helmfile/nats-cluster.yaml.gotmpl"
	natsNamespace = "nats-tenant"
	natsName      = "nats-tenant"
)

// natsTarget is the dedicated NATS cluster and what it is to be applied with.
type natsTarget struct {
	cluster    Cluster
	kubeconfig string
	values     []byte
}

// guardNATS checks, changing nothing, that the NetworkPolicy of the NATS
// cluster alone would change, and that it would keep every peer it admits but
// the addresses being removed. kubeconfigName is how the operator gave it.
func (r *run) guardNATS(ctx context.Context, kubeconfig, kubeconfigName string) (string, error) {
	if kubeconfig == "" {
		return "", fmt.Errorf("the Tenant NATS has a cluster of its own, whose NetworkPolicy changes: give %s", kubeconfigName)
	}
	if err := clustervalues.NATSLayerConflicts(r.cfg.ValuesDir); err != nil {
		return "", err
	}
	cluster, err := r.deps.Connect(kubeconfig)
	if err != nil {
		return "", fmt.Errorf("connect with %s: %w", kubeconfig, err)
	}
	values, err := r.plan.Inventory.TenantNATSValues()
	if err != nil {
		return "", err
	}
	target := &natsTarget{cluster: cluster, kubeconfig: kubeconfig, values: values}
	dir, err := os.MkdirTemp("", "minerva-join-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, clustervalues.NATSRelease+".yaml"), values, 0o600); err != nil {
		return "", err
	}
	if _, err := r.onlyNATSPeersChange(ctx, target, dir); err != nil {
		return "", err
	}
	r.nats = target
	return "only the peers of the NetworkPolicy of " + natsName + " would change", nil
}

// applyNATS applies nats-tenant with the new addresses and sees its
// NetworkPolicy running.
func (r *run) applyNATS(ctx context.Context) (string, error) {
	if r.nats == nil {
		return "the Platform serves the Tenant NATS", nil
	}
	if err := clustervalues.WriteNATSGenerated(r.cfg.ValuesDir, r.nats.values); err != nil {
		return "", err
	}
	generated := clustervalues.GeneratedDir(r.cfg.ValuesDir, clustervalues.NATSDir)
	// Again: the steps before this one take a while.
	want, err := r.onlyNATSPeersChange(ctx, r.nats, generated)
	if err != nil {
		return "", err
	}
	err = r.deps.Run(ctx, Command{
		Name: "helmfile", Args: r.natsArgs("sync"), Env: r.helmfileEnv(r.nats.kubeconfig, clustervalues.NATSDir),
	})
	if err != nil {
		return "", fmt.Errorf("helmfile sync: %w", err)
	}
	// helmfile succeeds when a selector matches nothing, so look.
	live, err := r.nats.cluster.Get(ctx, "networking.k8s.io/v1", "NetworkPolicy", natsNamespace, natsName)
	if err != nil {
		return "", err
	}
	running, err := peersOf(live)
	if err != nil {
		return "", err
	}
	for peer := range want {
		if !running[peer] {
			return "", fmt.Errorf("after the sync, the NetworkPolicy does not admit %s", peer)
		}
	}
	return "the Tenant NATS admits the clusters' nodes", nil
}

func (r *run) natsArgs(command string) []string {
	return []string{"-f", r.repoPath(natsHelmfile), "-l", "name=" + clustervalues.NATSRelease, command}
}

// onlyNATSPeersChange renders nats-tenant with the generated layer in
// generatedDir, compares it with what runs, and returns the peers it would
// admit.
func (r *run) onlyNATSPeersChange(ctx context.Context, target *natsTarget, generatedDir string) (map[string]bool, error) {
	env := r.helmfileEnv(target.kubeconfig, clustervalues.NATSDir)
	env["MINERVA_GENERATED_VALUES_DIR"] = generatedDir
	out, err := r.deps.Output(ctx, Command{Name: "helmfile", Args: r.natsArgs("template"), Env: env})
	if err != nil {
		return nil, fmt.Errorf("helmfile template: %w", err)
	}
	objects, err := decodeManifests(out)
	if err != nil {
		// The error could quote the output, which holds the values.
		return nil, errors.New("helmfile template did not print manifests")
	}
	var peers map[string]bool
	var differences []string
	compared := 0
	for _, rendered := range objects {
		kind := rendered.GetKind()
		if kind != "StatefulSet" && kind != "ConfigMap" && kind != "NetworkPolicy" {
			continue
		}
		live, err := target.cluster.Get(ctx, rendered.GetAPIVersion(), kind, natsNamespace, rendered.GetName())
		if err != nil {
			return nil, fmt.Errorf("%s %s/%s: %w (join updates an installed release)", kind, natsNamespace, rendered.GetName(), err)
		}
		switch kind {
		case "StatefulSet":
			got, err := containersOf(live)
			if err != nil {
				return nil, err
			}
			want, err := containersOf(rendered)
			if err != nil {
				return nil, err
			}
			differences = append(differences, differingFields(got, want)...)
			compared++
		case "ConfigMap":
			if !sameJSONValue(live.Object["data"], rendered.Object["data"]) {
				differences = append(differences, "ConfigMap "+rendered.GetName())
			}
		case "NetworkPolicy":
			running, err := peersOf(live)
			if err != nil {
				return nil, err
			}
			if peers, err = peersOf(rendered); err != nil {
				return nil, err
			}
			if lost := r.lostPeers(running, peers); len(lost) > 0 {
				differences = append(differences, "the NetworkPolicy would no longer admit "+strings.Join(lost, ", "))
			}
			compared++
		}
	}
	if compared != 2 {
		return nil, fmt.Errorf("%s does not render the StatefulSet and the NetworkPolicy of %s", natsHelmfile, natsName)
	}
	if len(differences) > 0 {
		return nil, fmt.Errorf("applying %s would change more than who it admits: %s. Make the %s directory of the values "+
			"directory and the checkout match what is installed", natsName, strings.Join(differences, "; "), clustervalues.NATSDir)
	}
	return peers, nil
}

// peersOf are the "<ports> <peer>" pairs a NetworkPolicy admits, a peer being
// its CIDR or else its JSON.
func peersOf(policy *unstructured.Unstructured) (map[string]bool, error) {
	ingress, _, err := unstructured.NestedSlice(policy.Object, "spec", "ingress")
	if err != nil {
		return nil, fmt.Errorf("the NetworkPolicy %s cannot be read: %w", policy.GetName(), err)
	}
	peers := map[string]bool{}
	for _, raw := range ingress {
		rule, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("the NetworkPolicy %s has a rule that cannot be read", policy.GetName())
		}
		var ports []string
		list, _ := rule["ports"].([]any)
		for _, p := range list {
			port, _ := p.(map[string]any)
			ports = append(ports, fmt.Sprint(port["port"]))
		}
		from, _ := rule["from"].([]any)
		for _, peer := range from {
			name := ""
			if m, ok := peer.(map[string]any); ok {
				name, _, _ = unstructured.NestedString(m, "ipBlock", "cidr")
			}
			if name == "" {
				text, err := json.Marshal(peer)
				if err != nil {
					return nil, err
				}
				name = string(text)
			}
			peers["port "+strings.Join(ports, ",")+" from "+name] = true
		}
	}
	return peers, nil
}

// lostPeers are those admitted now that would not be, other than the addresses
// of the cluster being removed.
func (r *run) lostPeers(running, planned map[string]bool) []string {
	var lost []string
	for peer := range running {
		if !planned[peer] && !r.isLiftedPeer(peer) {
			lost = append(lost, peer)
		}
	}
	slices.Sort(lost)
	return lost
}

func (r *run) isLiftedPeer(peer string) bool {
	_, cidr, _ := strings.Cut(peer, " from ")
	prefix, err := netip.ParsePrefix(cidr)
	return err == nil && slices.Contains(r.lifted, prefix)
}
