package kubeclient

import (
	"errors"
	"reflect"
	"testing"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestRegistryBuildsEachClusterOnceAndReusesTheClient(t *testing.T) {
	builds := map[string]int{}
	r := newRegistry(map[string]string{"a": "/k/a", "b": "/k/b"}, func(path string) (client.Client, error) {
		builds[path]++
		return fakeClient{path: path}, nil
	})

	first, err := r.Client("a")
	if err != nil {
		t.Fatalf("client a: %v", err)
	}
	second, _ := r.Client("a")
	other, _ := r.Client("b")

	if first != second {
		t.Error("second call for the same cluster built a new client")
	}
	if first == other {
		t.Error("clusters a and b share a client")
	}
	if builds["/k/a"] != 1 || builds["/k/b"] != 1 {
		t.Errorf("builds = %v, want one per cluster", builds)
	}
}

func TestRegistryRejectsUnknownCluster(t *testing.T) {
	r := newRegistry(map[string]string{"a": "/k/a"}, func(string) (client.Client, error) { return fakeClient{}, nil })

	_, err := r.Client("missing")

	if !errors.Is(err, ErrUnknownCluster) {
		t.Fatalf("err = %v, want ErrUnknownCluster", err)
	}
}

func TestRegistryDoesNotCacheBuildFailures(t *testing.T) {
	attempts := 0
	r := newRegistry(map[string]string{"a": "/k/a"}, func(string) (client.Client, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("apiserver unreachable")
		}
		return fakeClient{}, nil
	})

	if _, err := r.Client("a"); err == nil {
		t.Fatal("first call succeeded, want the build error")
	}
	if _, err := r.Client("a"); err != nil {
		t.Fatalf("second call: %v, want recovery once the cluster is reachable", err)
	}
}

func TestRegistryWithoutConfiguredClustersServesDefaultFromEnvironment(t *testing.T) {
	var built string
	r := newRegistry(nil, func(path string) (client.Client, error) {
		built = path
		return fakeClient{}, nil
	})

	if _, err := r.Client(DefaultClusterID); err != nil {
		t.Fatalf("default cluster: %v", err)
	}
	if built != "" {
		t.Errorf("built from %q, want the empty path (KUBECONFIG / in-cluster)", built)
	}
	if _, err := r.Client("other"); !errors.Is(err, ErrUnknownCluster) {
		t.Errorf("other cluster err = %v, want ErrUnknownCluster", err)
	}
}

// fakeClient only needs to be a distinct comparable client.Client value.
type fakeClient struct {
	client.Client
	path string
}

func TestNewRegistryFromEnvWithoutTheVariableServesTheDefaultCluster(t *testing.T) {
	r, err := NewRegistryFromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatalf("NewRegistryFromEnv: %v", err)
	}

	if ids := r.ClusterIDs(); !reflect.DeepEqual(ids, []string{DefaultClusterID}) {
		t.Errorf("cluster ids = %v, want [%s]", ids, DefaultClusterID)
	}
}

func TestRegistryRESTConfigLoadsEachClusterOnceAndRejectsUnknown(t *testing.T) {
	loads := map[string]int{}
	r := newRegistry(map[string]string{"a": "/k/a", "b": "/k/b"}, func(string) (client.Client, error) { return fakeClient{}, nil })
	r.loadConfig = func(path string) (*rest.Config, error) {
		loads[path]++
		return &rest.Config{Host: "https://" + path}, nil
	}

	a, err := r.RESTConfig("a")
	if err != nil {
		t.Fatalf("rest config a: %v", err)
	}
	if _, err := r.RESTConfig("a"); err != nil {
		t.Fatalf("second rest config a: %v", err)
	}
	b, _ := r.RESTConfig("b")
	_, missingErr := r.RESTConfig("missing")

	if a.Host != "https:///k/a" || b.Host != "https:///k/b" {
		t.Errorf("hosts = %q, %q; want each cluster's own config", a.Host, b.Host)
	}
	if loads["/k/a"] != 1 || loads["/k/b"] != 1 {
		t.Errorf("loads = %v, want one per cluster", loads)
	}
	if !errors.Is(missingErr, ErrUnknownCluster) {
		t.Errorf("err = %v, want ErrUnknownCluster", missingErr)
	}
}

func TestRegistryRESTConfigReturnsACopyCallersMayModify(t *testing.T) {
	r := newRegistry(map[string]string{"a": "/k/a"}, func(string) (client.Client, error) { return fakeClient{}, nil })
	r.loadConfig = func(string) (*rest.Config, error) { return &rest.Config{Host: "https://a"}, nil }

	first, _ := r.RESTConfig("a")
	first.Host = "https://tampered"
	second, _ := r.RESTConfig("a")

	if second.Host != "https://a" {
		t.Errorf("host = %q, a caller's change leaked into the shared config", second.Host)
	}
}

func TestRegistryRESTConfigDoesNotCacheLoadFailures(t *testing.T) {
	attempts := 0
	r := newRegistry(map[string]string{"a": "/k/a"}, func(string) (client.Client, error) { return fakeClient{}, nil })
	r.loadConfig = func(string) (*rest.Config, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("apiserver down")
		}
		return &rest.Config{Host: "https://a"}, nil
	}

	_, firstErr := r.RESTConfig("a")
	cfg, secondErr := r.RESTConfig("a")

	if firstErr == nil || secondErr != nil || cfg == nil {
		t.Fatalf("first err %v, second err %v, cfg %v; want a failure then recovery", firstErr, secondErr, cfg)
	}
}
