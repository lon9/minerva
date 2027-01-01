package join_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

// Removing a cluster whose nodes have public addresses takes their limits out
// of the other orchestrators (SEC-018).

// w3 has this address in the fixture, and w2 this limit once w3 is gone.
const w3Limit = `{"cidr":"192.0.2.10/32","ports":[80,443]}`

// newAddressedRemoval joins w3, which has a public address, next to w2.
func newAddressedRemoval(t *testing.T) (*removal, *connectedCluster) {
	t.Helper()
	f := newFixture(t)
	w2 := f.addConnected(t)
	r := removalOf(t, f)
	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), joinedLimits)
	r.opts.Connected = f.opts.Connected
	return r, w2
}

func (r *removal) generatedOf(id string) string {
	return filepath.Join(r.opts.ValuesDir, id, "generated", "orchestrator.yaml")
}

func (r *removal) refusedBy(t *testing.T, guard string, contains ...string) {
	t.Helper()
	result := r.remove()
	c := checkNamed(t, join.Result(result), guard)
	if c.Status != preflight.StatusFail {
		t.Fatalf("%s = %+v, want a refusal\n%+v", guard, c, result.Checks)
	}
	for _, s := range contains {
		if !strings.Contains(c.Detail, s) {
			t.Errorf("%s does not say %q: %s", guard, s, c.Detail)
		}
	}
	if len(r.world.changes) > 0 {
		t.Errorf("a refused removal changed something: %v", r.world.changes)
	}
}

func TestRemove_LiftsTheClustersLimitsFromTheOtherOrchestrators(t *testing.T) {
	r, w2 := newAddressedRemoval(t)

	r.removed(t)

	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), w2Limits)
	var synced []join.Command
	for _, c := range r.commands {
		if c.Env["KUBECONFIG"] == w2.cfg.KubeconfigFile {
			synced = append(synced, c)
		}
	}
	if len(synced) != 1 || !strings.HasSuffix(strings.Join(synced[0].Args, " "), "-l name=orchestrator sync") {
		t.Fatalf("commands on w2 = %+v, want one sync of the orchestrator", synced)
	}
	// The address is opened only once nothing of the cluster is left on the
	// Platform.
	certificate := r.world.index("platform delete Certificate/cert-manager/workload-client-w3")
	if lifted := r.world.index("run w2 sync"); certificate < 0 || lifted < certificate {
		t.Errorf("order = %v", r.world.changes)
	}
	generated, err := os.ReadFile(r.generatedOf("w2"))
	if err != nil || strings.Contains(string(generated), "192.0.2.10/32") {
		t.Errorf("w2's generated values = %s, %v", generated, err)
	}
}

// Two clusters behind one address: it stays limited while either is there.
func TestRemove_KeepsTheLimitOfAnAddressThatAnotherClusterHas(t *testing.T) {
	f := newFixture(t)
	w2 := f.addConnected(t)
	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{List: []string{"192.0.2.20", "192.0.2.10"}}
	r := removalOf(t, f)
	r.opts.Connected = f.opts.Connected

	r.removed(t)

	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), w2Limits)
}

func TestRemove_WithAddressesRefusesAndChangesNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		arrange func(t *testing.T, r *removal, w2 *connectedCluster)
		guard   string
		want    []string
	}{
		"no config file of a cluster that stays": {func(_ *testing.T, r *removal, _ *connectedCluster) {
			r.opts.Connected = nil
		}, "guard.connected-clusters", []string{"w2", "--connected-config"}},
		"the config file of the removed cluster": {func(_ *testing.T, r *removal, _ *connectedCluster) {
			r.opts.Connected = append(r.opts.Connected, r.cfg.Connected())
		}, "guard.connected-clusters", []string{"w3"}},
		"a kubeconfig of another cluster": {func(_ *testing.T, _ *removal, w2 *connectedCluster) {
			w2.cluster.issuer = "https://someone-else.test"
		}, "guard.connected-clusters", []string{"issuer"}},
		// Only the removed cluster's own addresses may lose their limit.
		"another running limit would be lifted": {func(t *testing.T, _ *removal, w2 *connectedCluster) {
			editLiveEnv(t, w2.cluster, limitsEnv, func(v string) string {
				return strings.TrimSuffix(v, "]") + `,{"cidr":"203.0.113.7/32","ports":[443]}]`
			})
		}, "guard.orchestrators", []string{"w2", "203.0.113.7/32"}},
		// A range that merely holds the address was set by someone else.
		"a wider range around the address would be lifted": {func(t *testing.T, _ *removal, w2 *connectedCluster) {
			editLiveEnv(t, w2.cluster, limitsEnv, func(v string) string {
				return strings.Replace(v, "192.0.2.10/32", "192.0.2.8/29", 1)
			})
		}, "guard.orchestrators", []string{"192.0.2.8/29"}},
		"more than the limits would change": {func(t *testing.T, _ *removal, w2 *connectedCluster) {
			editLiveEnv(t, w2.cluster, "ORCHESTRATOR_HYDRA_CLIENT_ID", func(string) string { return "set-by-hand" })
		}, "guard.orchestrators", []string{"ORCHESTRATOR_HYDRA_CLIENT_ID"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, w2 := newAddressedRemoval(t)
			tt.arrange(t, r, w2)

			r.refusedBy(t, tt.guard, tt.want...)
		})
	}
}

func TestRemove_LiftsTheLimitsOfASharedPlatformClusterToo(t *testing.T) {
	f := newFixture(t)
	f.sharedPlatform(t)
	r := removalOf(t, f)

	r.removed(t)

	sameJSON(t, liveEnv(t, f.platform, limitsEnv), `[{"cidr":"198.51.100.1/32","ports":[80,443,4222]}]`)
	var syncs [][]string
	for _, c := range r.commands {
		if slices.Contains(c.Args, "sync") {
			syncs = append(syncs, selected(c.Args))
		}
	}
	if len(syncs) != 3 || !slices.Equal(syncs[2], []string{"orchestrator"}) {
		t.Errorf("syncs = %v, want default's orchestrator last", syncs)
	}
}

// The connection file is how a run again knows which addresses go.
func TestRemove_ARerunLiftsTheLimitsAfterAnOrchestratorFailed(t *testing.T) {
	r, w2 := newAddressedRemoval(t)
	r.fail["name=orchestrator sync"] = errors.New("release orchestrator failed")

	result := r.remove()

	check := checkNamed(t, join.Result(result), "existing-clusters")
	if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, "w2") {
		t.Fatalf("existing-clusters = %+v", check)
	}
	if _, err := os.Stat(r.connectionFile()); err != nil {
		t.Fatalf("connection.yaml: %v", err)
	}
	if got := liveEnv(t, w2.cluster, limitsEnv); !strings.Contains(got, "192.0.2.10/32") {
		t.Fatalf("limits = %s, want %s still there", got, w3Limit)
	}

	delete(r.fail, "name=orchestrator sync")
	r.removed(t)
	sameJSON(t, liveEnv(t, w2.cluster, limitsEnv), w2Limits)
}
