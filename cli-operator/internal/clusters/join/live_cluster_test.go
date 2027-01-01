package join

import (
	"context"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

var (
	secretKind    = schema.GroupVersionKind{Version: "v1", Kind: "Secret"}
	namespaceKind = schema.GroupVersionKind{Version: "v1", Kind: "Namespace"}
)

// lateMapper learns its kinds only on a Reset, as discovery does for a CRD
// applied after it was cached.
type lateMapper struct {
	meta.RESTMapper
	known  *meta.DefaultRESTMapper
	resets int
}

func (m *lateMapper) Reset() {
	m.resets++
	m.RESTMapper = m.known
}

func newTestCluster() (*LiveCluster, *dynamicfake.FakeDynamicClient, *lateMapper) {
	known := meta.NewDefaultRESTMapper([]schema.GroupVersion{{Version: "v1"}})
	known.Add(secretKind, meta.RESTScopeNamespace)
	known.Add(namespaceKind, meta.RESTScopeRoot)
	mapper := &lateMapper{RESTMapper: meta.NewDefaultRESTMapper(nil), known: known}
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	return &LiveCluster{endpoint: "https://api.test:6443", client: client, mapper: mapper}, client, mapper
}

func TestLiveCluster_CreateLeavesAnObjectThatExistsAlone(t *testing.T) {
	cluster, _, mapper := newTestCluster()
	ctx := context.Background()

	created, err := cluster.Create(ctx, secretObject("ns", "s", map[string]string{"k": "first"}))
	if err != nil || !created {
		t.Fatalf("Create = %v, %v", created, err)
	}
	created, err = cluster.Create(ctx, secretObject("ns", "s", map[string]string{"k": "second"}))
	if err != nil || created {
		t.Fatalf("second Create = %v, %v, want it left alone", created, err)
	}

	data, err := secretData(ctx, cluster, "ns", "s", "k")
	if err != nil || data["k"] != "first" {
		t.Errorf("data = %v, %v", data, err)
	}
	if mapper.resets != 1 {
		t.Errorf("resets = %d, want the mapping looked up again once", mapper.resets)
	}
}

func TestLiveCluster_PutsObjectsInTheirScope(t *testing.T) {
	cluster, client, _ := newTestCluster()
	ctx := context.Background()

	if _, err := cluster.Create(ctx, secretObject("", "unnamed", nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := cluster.Create(ctx, namespaceObject("n")); err != nil {
		t.Fatal(err)
	}

	got := []string{}
	for _, a := range client.Actions() {
		got = append(got, a.GetResource().Resource+":"+a.GetNamespace())
	}
	if len(got) != 2 || got[0] != "secrets:default" || got[1] != "namespaces:" {
		t.Errorf("actions = %v", got)
	}
}

func TestLiveCluster_GetReportsAMissingObjectAndAnUnknownKind(t *testing.T) {
	cluster, _, _ := newTestCluster()

	if _, err := cluster.Get(context.Background(), "v1", "Secret", "ns", "none"); !apierrors.IsNotFound(err) {
		t.Errorf("err = %v, want not found", err)
	}
	_, err := cluster.Get(context.Background(), "cert-manager.io/v1", "Certificate", "ns", "c")
	if err == nil || apierrors.IsNotFound(err) {
		t.Errorf("err = %v, want an unknown kind, which is not a missing object", err)
	}
}

func TestLiveCluster_ApplyIsAForcedServerSideApply(t *testing.T) {
	cluster, client, _ := newTestCluster()
	var got k8stesting.PatchActionImpl
	client.PrependReactor("patch", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		got = a.(k8stesting.PatchActionImpl)
		return true, &unstructured.Unstructured{Object: map[string]any{}}, nil
	})

	if err := cluster.Apply(context.Background(), "manager", secretObject("ns", "s", nil)); err != nil {
		t.Fatal(err)
	}

	options := got.PatchOptions
	if got.PatchType != types.ApplyPatchType || options.FieldManager != "manager" || options.Force == nil || !*options.Force {
		t.Errorf("patch = %s %+v", got.PatchType, options)
	}
}
