package join_test

import (
	"context"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/join"
	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// removal is an installation that w3 was joined to, STANDBY, and what remove
// is given. The registry keeps a row until it is removed, whatever
// project-admin is applied with.
type removal struct {
	*fixture
	rows      []*projectv1.ClusterInfo
	removeErr error
	revokeErr error
	opts      join.RemoveOptions
	deps      join.RemoveDeps
}

type removalIAM struct{ r *removal }

func (i removalIAM) WhoAmI(ctx context.Context) (*iamv1.WhoAmIResponse, error) {
	return i.r.iam.WhoAmI(ctx)
}

func (i removalIAM) ListInternalServiceAccounts(context.Context) iter.Seq2[*iamv1.ServiceAccount, error] {
	return func(yield func(*iamv1.ServiceAccount, error) bool) {
		for name := range i.r.iam.accounts {
			if !yield(&iamv1.ServiceAccount{ServiceAccountId: "sa-" + name, Name: name}, nil) {
				return
			}
		}
	}
}

func (i removalIAM) RevokeTrustedSystemService(_ context.Context, id string) error {
	if i.r.revokeErr != nil {
		return i.r.revokeErr
	}
	i.r.world.record("iam revoke %s", id)
	delete(i.r.iam.registered, id)
	return nil
}

func (i removalIAM) LeaveServiceGroup(_ context.Context, id, service string) error {
	if i.r.revokeErr != nil {
		return i.r.revokeErr
	}
	i.r.world.record("iam leave %s %s", service, id)
	i.r.iam.groupMembers[service] = slices.DeleteFunc(i.r.iam.groupMembers[service], func(m string) bool { return m == id })
	return nil
}

// newRemoval joins w3, whose nodes have no public address, and forgets what
// the join changed.
func newRemoval(t *testing.T) *removal {
	t.Helper()
	f := newFixture(t)
	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{None: true}
	return removalOf(t, f)
}

// removalOf joins w3 as the fixture has it, and forgets what the join changed.
func removalOf(t *testing.T, f *fixture) *removal {
	t.Helper()
	f.passed(t)
	r := &removal{fixture: f, rows: f.registry(t)}
	f.world.changes = nil
	f.commands = nil
	// Another cluster's account stays trusted.
	f.iam.accounts["orchestrator-w30"] = 1
	f.iam.registered["sa-orchestrator-w30"] = "||orchestrator"
	r.opts = join.RemoveOptions{
		ID: "w3", ValuesDir: f.cfg.ValuesDir, PlatformKubeconfig: f.cfg.Platform.KubeconfigFile,
		RepoDir: repoDir, AudiencePrefix: f.opts.AudiencePrefix,
		PollInterval: f.opts.PollInterval, WaitTimeout: f.opts.WaitTimeout,
	}
	r.deps = join.RemoveDeps{
		ListClusters: func(context.Context) ([]*projectv1.ClusterInfo, error) { return slices.Clone(r.rows), nil },
		RemoveCluster: func(_ context.Context, id string) error {
			if r.removeErr != nil {
				return r.removeErr
			}
			f.world.record("unregister %s", id)
			r.rows = slices.DeleteFunc(r.rows, func(c *projectv1.ClusterInfo) bool { return c.GetClusterId() == id })
			return nil
		},
		AwaitConnections: f.deps.AwaitConnections,
		Platform:         f.deps.Platform,
		Connect:          f.deps.Connect,
		Run:              f.deps.Run,
		Output:           f.deps.Output,
		IAM: func(context.Context) (join.RemovalIAM, io.Closer, error) {
			return removalIAM{r}, io.NopCloser(nil), nil
		},
		Log: &f.log,
	}
	return r
}

func (r *removal) remove() join.RemoveResult {
	return join.Remove(context.Background(), r.opts, r.deps)
}

func (r *removal) removed(t *testing.T) {
	t.Helper()
	result := r.remove()
	if err := result.Err(); err != nil {
		t.Fatalf("remove: %v\n%+v\n%s", err, result.Checks, r.log.String())
	}
}

func (r *removal) row(t *testing.T, id string) *projectv1.ClusterInfo {
	t.Helper()
	for _, c := range r.rows {
		if c.GetClusterId() == id {
			return c
		}
	}
	t.Fatalf("no row %s", id)
	return nil
}

func (r *removal) connectionFile() string {
	return filepath.Join(r.opts.ValuesDir, "w3", "connection.yaml")
}

func selected(args []string) []string {
	var names []string
	for i, arg := range args {
		if arg == "-l" {
			names = append(names, strings.TrimPrefix(args[i+1], "name="))
		}
	}
	return names
}

// project-admin goes first: from then on the cluster cannot become ACTIVE, so
// no service loses a cluster that takes Projects.
func TestRemove_AppliesProjectAdminAloneBeforeItTakesTheConnectionsAway(t *testing.T) {
	r := newRemoval(t)

	r.removed(t)

	var syncs [][]string
	for _, c := range r.commands {
		if slices.Contains(c.Args, "sync") {
			syncs = append(syncs, selected(c.Args))
		}
	}
	if len(syncs) != 2 || !slices.Equal(syncs[0], []string{"project-admin"}) || len(syncs[1]) != 12 ||
		slices.Contains(syncs[1], "project-admin") {
		t.Fatalf("syncs = %v", syncs)
	}
	first := r.world.index("name=project-admin sync")
	secrets := r.world.index("platform apply Secret/application/kube-clusters")
	unregister := r.world.index("unregister w3")
	if first < 0 || secrets < first || unregister < secrets {
		t.Errorf("order = %v", r.world.changes)
	}
}

func TestRemove_WaitsUntilTheServicesHoldNothingOfTheCluster(t *testing.T) {
	f := newFixture(t)
	f.sharedPlatform(t)
	f.cfg.PublicAddresses = clusterconfig.PublicAddresses{None: true}
	r := removalOf(t, f)
	r.awaited = nil

	r.removed(t)

	if len(r.awaited) != 1 {
		t.Fatalf("waited %d times, want once, after the connection is taken away: %v", len(r.awaited), r.awaited)
	}
	if _, held := r.awaited[0].want["w3"]; held || r.awaited[0].want["default"] == "" || len(r.awaited[0].services) != 11 {
		t.Errorf("wanted = %v for %d services, want default alone for 11", r.awaited[0].want, len(r.awaited[0].services))
	}
}

// With no cluster left, the services keep the list they had (an empty
// directory is not a list), so there is nothing to wait for.
func TestRemove_WaitsForNothingWhenNoClusterRemains(t *testing.T) {
	r := newRemoval(t)
	r.awaited = nil

	r.removed(t)

	if len(r.awaited) != 0 {
		t.Errorf("waited: %v", r.awaited)
	}
}

func TestRemove_LeavesNothingOfTheClusterOnThePlatform(t *testing.T) {
	r := newRemoval(t)
	own := filepath.Join(r.opts.ValuesDir, "w3", "bootstrap", "orchestrator.yaml")

	r.removed(t)

	for _, s := range platformDeployments(t) {
		if s.name == "project-admin" || s.name == "iam-admin" {
			continue
		}
		secret := r.platform.objects[key("Secret", s.namespace, "kube-clusters")]
		data, _, _ := unstructured.NestedStringMap(secret.Object, "data")
		if _, ok := data["w3.kubeconfig"]; ok {
			t.Errorf("%s: the Secret still has w3", s.namespace)
		}
	}
	bundle, _, _ := unstructured.NestedString(r.platform.objects[key("ConfigMap", "iam", "cluster-ca")].Object, "data", "ca.crt")
	if strings.Contains(bundle, strings.TrimSpace(r.target.ca)) {
		t.Error("cluster-ca still has w3's CA")
	}
	admin, err := os.ReadFile(filepath.Join(r.opts.ValuesDir, "platform", "generated", "project-admin.yaml"))
	if err != nil || strings.Contains(string(admin), "w3") {
		t.Errorf("project-admin = %s, %v", admin, err)
	}
	if len(r.rows) != 1 {
		t.Errorf("rows = %v, want default alone", r.rows)
	}
	if len(r.iam.registered) != 1 || r.iam.registered["sa-orchestrator-w30"] == "" {
		t.Errorf("trusted = %v, want w30's account alone", r.iam.registered)
	}
	for _, gone := range []string{
		"platform delete Certificate/cert-manager/workload-client-w3", "platform delete Secret/cert-manager/workload-client-w3",
	} {
		if r.world.index(gone) < 0 {
			t.Errorf("no %q in %v", gone, r.world.changes)
		}
	}
	for _, gone := range []string{r.connectionFile(), filepath.Join(r.opts.ValuesDir, "w3", "generated")} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v, want it gone", gone, err)
		}
	}
	// What the operator writes, and the client ids, are not join's to delete.
	if _, err := os.Stat(own); err != nil {
		t.Errorf("%s: %v, want it kept", own, err)
	}
}

func TestRemove_RefusesAndChangesNothing(t *testing.T) {
	for name, tt := range map[string]struct {
		arrange func(t *testing.T, r *removal)
		guard   string
		want    string
	}{
		"the cluster is ACTIVE": {func(t *testing.T, r *removal) { r.row(t, "w3").State = "ACTIVE" },
			"guard.registration", "ACTIVE"},
		"the cluster is DRAINING": {func(t *testing.T, r *removal) { r.row(t, "w3").State = "DRAINING" },
			"guard.registration", "DRAINING"},
		"it holds reservations": {func(t *testing.T, r *removal) { r.row(t, "w3").ReservedUnits = 3 },
			"guard.registration", "3 reserved"},
		"the bundled cluster": {func(_ *testing.T, r *removal) { r.opts.ID = "default" },
			"guard.registration", "default"},
		"nothing of the cluster is there": {func(_ *testing.T, r *removal) { r.opts.ID = "w9" },
			"guard.registration", "nothing"},
		// Only a wrong values directory lacks it: join writes it before it
		// registers, and without it the addresses to unlimit are unknown.
		"a registered cluster has no connection file": {func(t *testing.T, r *removal) {
			if err := os.Remove(r.connectionFile()); err != nil {
				t.Fatal(err)
			}
		}, "guard.registration", "connection.yaml"},
		"a config file is given though no address goes": {func(_ *testing.T, r *removal) {
			r.opts.Connected = []clusterconfig.Connected{{ID: "w2"}}
		}, "guard.connected-clusters", "w2"},
		"the caller is not a human Operator": {func(_ *testing.T, r *removal) { r.iam.notOperator = true },
			"guard.operator", "human Operator"},
		"the caller is the cluster automation": {func(_ *testing.T, r *removal) { r.iam.asAutomation() },
			"guard.operator", "Operator"},
		"another cluster's connection file is missing": {func(_ *testing.T, r *removal) {
			r.rows = append(r.rows, &projectv1.ClusterInfo{ClusterId: "w4", State: "ACTIVE", ApiServerUrl: "https://w4.test:6443"})
		}, "guard.values", "w4"},
		"a values layer overrides what is generated": {func(t *testing.T, r *removal) {
			dir := filepath.Join(r.opts.ValuesDir, "platform", "values")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "project-admin.yaml"), []byte("clusters: []\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "guard.platform-layers", "clusters"},
		"a release would lose another connection": {func(_ *testing.T, r *removal) {
			secret := r.platform.objects[key("Secret", "application", "kube-clusters")]
			data, _, _ := unstructured.NestedStringMap(secret.Object, "data")
			data["w7.kubeconfig"] = data["w3.kubeconfig"]
			_ = unstructured.SetNestedStringMap(secret.Object, data, "data")
		}, "guard.platform-connections", "w7"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRemoval(t)
			tt.arrange(t, r)
			registered := len(r.iam.registered)

			result := r.remove()

			check := checkNamed(t, join.Result(result), tt.guard)
			if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, tt.want) {
				t.Errorf("%s = %+v, want a failure that says %q", tt.guard, check, tt.want)
			}
			if result.Err() == nil || len(r.world.changes) != 0 || len(r.iam.registered) != registered {
				t.Errorf("err = %v, changes = %v", result.Err(), r.world.changes)
			}
			if _, err := os.Stat(r.connectionFile()); name != "a registered cluster has no connection file" && err != nil {
				t.Errorf("connection.yaml: %v", err)
			}
		})
	}
}

// Step 6 may stop before project-admin registers the cluster: the Platform
// still holds its connection.
func TestRemove_AClusterThatWasNeverRegistered(t *testing.T) {
	r := newRemoval(t)
	r.rows = r.rows[:1]

	r.removed(t)

	if r.world.index("unregister") >= 0 {
		t.Errorf("changes = %v, want no row removed", r.world.changes)
	}
	if _, err := os.Stat(r.connectionFile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("connection.yaml: %v, want it gone", err)
	}
}

func TestRemove_ARunThatStoppedIsFinishedByRunningItAgain(t *testing.T) {
	for name, tt := range map[string]struct {
		breakIt, mend func(r *removal)
		step          string
	}{
		"project-admin's sync": {
			func(r *removal) { r.fail["name=project-admin sync"] = errors.New("exit status 1") },
			func(r *removal) { delete(r.fail, "name=project-admin sync") }, "project-admin"},
		"the sync of the other releases": {
			func(r *removal) { r.fail["name=application-admin"] = errors.New("exit status 1") },
			func(r *removal) { delete(r.fail, "name=application-admin") }, "connections"},
		"the removal of the row": {
			func(r *removal) { r.removeErr = errors.New("unavailable") },
			func(r *removal) { r.removeErr = nil }, "unregister"},
		// The row is gone by now.
		"a revocation": {
			func(r *removal) { r.revokeErr = errors.New("unavailable") },
			func(r *removal) { r.revokeErr = nil }, "trusted-services"},
		"the client certificate": {
			func(r *removal) {
				r.platform.deleteErr[key("Certificate", "cert-manager", "workload-client-w3")] = errors.New("forbidden")
			},
			func(r *removal) { clear(r.platform.deleteErr) }, "mtls"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRemoval(t)
			tt.breakIt(r)

			result := r.remove()

			if check := checkNamed(t, join.Result(result), tt.step); check.Status != preflight.StatusFail {
				t.Fatalf("%s = %+v, want it to fail", tt.step, check)
			}
			// A rerun needs the file to know what it is removing.
			if _, err := os.Stat(r.connectionFile()); err != nil {
				t.Fatalf("connection.yaml: %v", err)
			}

			tt.mend(r)
			r.removed(t)
		})
	}
}

// A key that someone else applied too survives server-side apply, and join
// would refuse to remove it later.
func TestRemove_FailsIfASecretKeepsTheCluster(t *testing.T) {
	r := newRemoval(t)
	r.platform.keeps = "w3.kubeconfig"

	result := r.remove()

	check := checkNamed(t, join.Result(result), "connections")
	if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, "w3.kubeconfig") {
		t.Errorf("connections = %+v", check)
	}
	if r.world.index("unregister") >= 0 {
		t.Error("the row was removed while a service keeps the connection")
	}
}

// ADR-0151: removing the cluster takes its cache's account out of the registry's
// group, so the credentials the cache holds pull nothing from then on.
func TestRemove_TakesTheCacheSyncAccountOutOfTheRegistryGroup(t *testing.T) {
	r := newRemoval(t)
	if got := r.iam.groupMembers["registry"]; len(got) != 1 {
		t.Fatalf("before: registry group = %v, want the cache sync account", got)
	}

	r.removed(t)

	if got := r.iam.groupMembers["registry"]; len(got) != 0 {
		t.Errorf("registry group = %v, want it empty", got)
	}
}
