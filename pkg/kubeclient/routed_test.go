package kubeclient

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/lon9/minerva/pkg/envensure"
)

// routedFixture serves clusters each backed by its own fake client, so a test
// can see which cluster a call landed on.
type routedFixture struct {
	clusters map[string]client.Client
	registry *Registry
}

func newRoutedFixture(ids ...string) routedFixture {
	f := routedFixture{clusters: map[string]client.Client{}}
	paths := map[string]string{}
	for _, id := range ids {
		f.clusters[id] = fake.NewClientBuilder().Build()
		paths[id] = id
	}
	f.registry = newRegistry(paths, func(id string) (client.Client, error) { return f.clusters[id], nil })
	return f
}

func namespace(name string) *corev1.Namespace {
	return &corev1.Namespace{Name: name}
}

func existsIn(t *testing.T, c client.Client, name string) bool {
	t.Helper()
	err := c.Get(context.Background(), client.ObjectKey{Name: name}, &corev1.Namespace{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatalf("get %s: %v", name, err)
	}
	return err == nil
}

func TestRoutedClientWritesToTheClusterNamedInTheContext(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)

	err := routed.Create(WithCluster(context.Background(), "b"), namespace("env-1"))

	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !existsIn(t, f.clusters["b"], "env-1") {
		t.Error("object missing from cluster b")
	}
	if existsIn(t, f.clusters["a"], "env-1") {
		t.Error("object leaked into cluster a")
	}
}

func TestRoutedClientReadsFromTheClusterNamedInTheContext(t *testing.T) {
	f := newRoutedFixture("a", "b")
	if err := f.clusters["a"].Create(context.Background(), namespace("only-in-a")); err != nil {
		t.Fatal(err)
	}
	routed := NewRouted(f.registry)

	errA := routed.Get(WithCluster(context.Background(), "a"), client.ObjectKey{Name: "only-in-a"}, &corev1.Namespace{})
	errB := routed.Get(WithCluster(context.Background(), "b"), client.ObjectKey{Name: "only-in-a"}, &corev1.Namespace{})

	if errA != nil {
		t.Errorf("get from a: %v", errA)
	}
	if !apierrors.IsNotFound(errB) {
		t.Errorf("get from b: %v, want NotFound", errB)
	}
}

func TestRoutedClientRoutesListUpdateDeleteAndStatus(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)
	ctx := WithCluster(context.Background(), "b")
	ns := namespace("env-1")
	if err := routed.Create(ctx, ns); err != nil {
		t.Fatal(err)
	}

	var list corev1.NamespaceList
	if err := routed.List(ctx, &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("list = %d items, %v; want 1", len(list.Items), err)
	}
	ns.Labels = map[string]string{"k": "v"}
	if err := routed.Update(ctx, ns); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := routed.Status().Update(ctx, ns); err != nil {
		t.Fatalf("status update: %v", err)
	}
	if err := routed.Delete(ctx, ns); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if existsIn(t, f.clusters["b"], "env-1") {
		t.Error("object still in cluster b after delete")
	}
}

func TestRoutedClientWithoutClusterFailsClosedWhenSeveralClustersAreConfigured(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)

	err := routed.Create(context.Background(), namespace("env-1"))

	if !errors.Is(err, ErrNoClusterInContext) {
		t.Fatalf("err = %v, want ErrNoClusterInContext", err)
	}
	if existsIn(t, f.clusters["a"], "env-1") || existsIn(t, f.clusters["b"], "env-1") {
		t.Error("object was written despite no cluster being chosen")
	}
}

func TestRoutedClientWithoutClusterUsesTheOnlyConfiguredCluster(t *testing.T) {
	f := newRoutedFixture("solo")
	routed := NewRouted(f.registry)

	if err := routed.Create(context.Background(), namespace("env-1")); err != nil {
		t.Fatalf("create: %v", err)
	}

	if !existsIn(t, f.clusters["solo"], "env-1") {
		t.Error("object missing from the only cluster")
	}
}

func TestRoutedClientRejectsAClusterTheRegistryDoesNotKnow(t *testing.T) {
	f := newRoutedFixture("a")
	routed := NewRouted(f.registry)

	err := routed.Create(WithCluster(context.Background(), "ghost"), namespace("env-1"))

	if !errors.Is(err, ErrUnknownCluster) {
		t.Fatalf("err = %v, want ErrUnknownCluster", err)
	}
}

func TestRoutedClientResolvesTheClusterLazilyAndOncePerContext(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)
	lookups := 0
	ctx := WithClusterLookup(context.Background(), func(context.Context) (string, error) {
		lookups++
		return "b", nil
	})
	if lookups != 0 {
		t.Fatal("lookup ran before any client call")
	}

	if err := routed.Create(ctx, namespace("env-1")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := routed.Get(ctx, client.ObjectKey{Name: "env-1"}, &corev1.Namespace{}); err != nil {
		t.Fatalf("get: %v", err)
	}

	if lookups != 1 {
		t.Errorf("lookups = %d, want 1", lookups)
	}
	if !existsIn(t, f.clusters["b"], "env-1") {
		t.Error("object missing from the looked-up cluster b")
	}
}

func TestRoutedClientReportsAMissingScopeAsNotFound(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)
	ctx := WithClusterLookup(context.Background(), func(context.Context) (string, error) {
		return "", ErrScopeNotFound
	})

	err := routed.Get(ctx, client.ObjectKey{Name: "x"}, &corev1.Namespace{})

	if !apierrors.IsNotFound(err) {
		t.Fatalf("err = %v, want a Kubernetes NotFound so callers do not reveal which ids exist", err)
	}
}

func TestRoutedClientPropagatesLookupFailures(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)
	boom := errors.New("project service down")
	ctx := WithClusterLookup(context.Background(), func(context.Context) (string, error) { return "", boom })

	err := routed.Create(ctx, namespace("env-1"))

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the lookup failure", err)
	}
}

func TestEnvironmentClusterLookupMapsDirectoryResults(t *testing.T) {
	dir := &stubDirectory{infos: map[string]envensure.Info{"p1/e1": {ID: "e1", ProjectID: "p1", ClusterID: "c9"}}}
	lookup := NewEnvironmentClusterLookup(dir)

	got, err := lookup(context.Background(), "p1", "e1")
	_, missing := lookup(context.Background(), "p1", "nope")

	if err != nil || got != "c9" {
		t.Fatalf("lookup = %q, %v; want c9", got, err)
	}
	if !errors.Is(missing, ErrScopeNotFound) {
		t.Errorf("missing err = %v, want ErrScopeNotFound", missing)
	}
}

func TestEnvironmentClusterLookupCachesSuccessfulResolutions(t *testing.T) {
	dir := &stubDirectory{infos: map[string]envensure.Info{"p1/e1": {ID: "e1", ProjectID: "p1", ClusterID: "c9"}}}
	lookup := NewEnvironmentClusterLookup(dir)

	for range 3 {
		if _, err := lookup(context.Background(), "p1", "e1"); err != nil {
			t.Fatal(err)
		}
	}

	if dir.calls != 1 {
		t.Errorf("directory calls = %d, want 1 (an environment never changes cluster)", dir.calls)
	}
}

func TestEnvironmentClusterLookupDoesNotCacheFailures(t *testing.T) {
	dir := &stubDirectory{infos: map[string]envensure.Info{}}
	lookup := NewEnvironmentClusterLookup(dir)
	_, _ = lookup(context.Background(), "p1", "e1")
	dir.infos["p1/e1"] = envensure.Info{ID: "e1", ProjectID: "p1", ClusterID: "c9"}

	got, err := lookup(context.Background(), "p1", "e1")

	if err != nil || got != "c9" {
		t.Fatalf("lookup after the environment appeared = %q, %v; want c9", got, err)
	}
}

func TestEnvironmentClusterLookupRejectsAnEnvironmentWithoutACluster(t *testing.T) {
	dir := &stubDirectory{infos: map[string]envensure.Info{"p1/e1": {ID: "e1", ProjectID: "p1"}}}
	lookup := NewEnvironmentClusterLookup(dir)

	_, err := lookup(context.Background(), "p1", "e1")

	if err == nil || errors.Is(err, ErrScopeNotFound) {
		t.Fatalf("err = %v, want a plain error (Project Service returned no cluster_id)", err)
	}
}

type stubDirectory struct {
	infos map[string]envensure.Info
	calls int
}

func (d *stubDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	d.calls++
	info, ok := d.infos[projectID+"/"+environmentID]
	if !ok {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return info, nil
}

func TestRoutedClientDoesNotCacheALookupThatFailedBecauseItsContextWasCancelled(t *testing.T) {
	f := newRoutedFixture("a", "b")
	routed := NewRouted(f.registry)
	base := WithClusterLookup(context.Background(), func(ctx context.Context) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "b", nil
	})
	cancelled, cancel := context.WithCancel(base)
	cancel()

	firstErr := routed.Create(cancelled, namespace("env-1"))
	secondErr := routed.Create(base, namespace("env-1"))

	if !errors.Is(firstErr, context.Canceled) {
		t.Fatalf("first err = %v, want context.Canceled", firstErr)
	}
	if secondErr != nil {
		t.Fatalf("second call on a healthy context: %v, want the lookup retried", secondErr)
	}
}
