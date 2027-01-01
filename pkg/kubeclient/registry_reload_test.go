package kubeclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func writeClusterFile(t *testing.T, dir, id, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, id+KubeconfigSuffix), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sortedIDs(r *Registry) []string {
	ids := r.ClusterIDs()
	sort.Strings(ids)
	return ids
}

func newTestDirRegistry(t *testing.T, dir string) (*Registry, *atomic.Int32) {
	t.Helper()
	var builds atomic.Int32
	r, err := newDirRegistry(dir, func(path string) (client.Client, error) {
		builds.Add(1)
		return fakeClient{path: path}, nil
	})
	if err != nil {
		t.Fatalf("newDirRegistry: %v", err)
	}
	r.loadConfig = func(path string) (*rest.Config, error) { return &rest.Config{Host: "https://" + path}, nil }
	return r, &builds
}

func TestDirRegistryServesOneClusterPerKubeconfigFile(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	writeClusterFile(t, dir, "b", "B")

	r, _ := newTestDirRegistry(t, dir)

	if got := sortedIDs(r); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("cluster ids = %v, want [a b]", got)
	}
}

func TestDirRegistryIgnoresFilesThatAreNotClusterKubeconfigs(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	for _, name := range []string{"..data", "README", ".hidden" + KubeconfigSuffix, KubeconfigSuffix} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	r, _ := newTestDirRegistry(t, dir)

	if got := sortedIDs(r); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("cluster ids = %v, want [a]", got)
	}
}

func TestDirRegistryFailsAtStartWhenNoClusterIsConfigured(t *testing.T) {
	_, err := newDirRegistry(t.TempDir(), func(string) (client.Client, error) { return fakeClient{}, nil })

	if err == nil {
		t.Fatal("an empty directory started a registry, want an error")
	}
}

func TestRefreshAddsANewCluster(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	r, _ := newTestDirRegistry(t, dir)
	writeClusterFile(t, dir, "b", "B")

	if err := r.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	if got := sortedIDs(r); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("cluster ids = %v, want [a b]", got)
	}
	if _, err := r.Client("b"); err != nil {
		t.Fatalf("client for the new cluster: %v", err)
	}
}

func TestRefreshRemovesAClusterWhoseFileIsGone(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	writeClusterFile(t, dir, "b", "B")
	r, _ := newTestDirRegistry(t, dir)
	if _, err := r.Client("b"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "b"+KubeconfigSuffix)); err != nil {
		t.Fatal(err)
	}

	if err := r.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	if _, err := r.Client("b"); !errors.Is(err, ErrUnknownCluster) {
		t.Fatalf("client err = %v, want ErrUnknownCluster", err)
	}
	if _, err := r.RESTConfig("b"); !errors.Is(err, ErrUnknownCluster) {
		t.Fatalf("rest config err = %v, want ErrUnknownCluster", err)
	}
	if got := sortedIDs(r); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("cluster ids = %v, want [a]", got)
	}
}

func TestRefreshDropsTheCachedClientAndConfigOfAChangedKubeconfig(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A1")
	r, builds := newTestDirRegistry(t, dir)
	if _, err := r.Client("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RESTConfig("a"); err != nil {
		t.Fatal(err)
	}
	before := r.Fingerprint("a")
	writeClusterFile(t, dir, "a", "A2")

	if err := r.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if _, err := r.Client("a"); err != nil {
		t.Fatal(err)
	}

	if builds.Load() != 2 {
		t.Errorf("builds = %d, want the client rebuilt once after the change", builds.Load())
	}
	if r.Fingerprint("a") == before {
		t.Error("fingerprint did not change with the kubeconfig")
	}
}

func TestRefreshKeepsTheCachedClientOfAnUnchangedKubeconfig(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	writeClusterFile(t, dir, "b", "B1")
	r, builds := newTestDirRegistry(t, dir)
	first, _ := r.Client("a")
	writeClusterFile(t, dir, "b", "B2")

	if err := r.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	second, _ := r.Client("a")

	if first != second || builds.Load() != 1 {
		t.Errorf("builds = %d, want cluster a's client kept when only b changed", builds.Load())
	}
}

func TestRefreshKeepsThePreviousListWhenTheDirectoryIsEmptyOrMissing(t *testing.T) {
	for name, mutate := range map[string]func(dir string){
		"empty":   func(dir string) { _ = os.Remove(filepath.Join(dir, "a"+KubeconfigSuffix)) },
		"missing": func(dir string) { _ = os.RemoveAll(dir) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "clusters")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeClusterFile(t, dir, "a", "A")
			r, _ := newTestDirRegistry(t, dir)
			mutate(dir)

			err := r.Refresh()

			if err == nil {
				t.Error("Refresh succeeded, want an error")
			}
			if got := sortedIDs(r); !reflect.DeepEqual(got, []string{"a"}) {
				t.Errorf("cluster ids = %v, want the previous [a] kept, not a fall back to %q", got, DefaultClusterID)
			}
			if _, err := r.Client("a"); err != nil {
				t.Errorf("client after a failed refresh: %v", err)
			}
		})
	}
}

func TestWatchRefreshesUntilTheContextEnds(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	r, _ := newTestDirRegistry(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Watch(ctx, 5*time.Millisecond, nil)

	writeClusterFile(t, dir, "b", "B")

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := r.Client("b"); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the watch never picked up the new cluster")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNewRegistryFromEnvReadsTheClustersDirectory(t *testing.T) {
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")

	r, err := NewRegistryFromEnv(func(key string) string {
		if key == ClustersDirEnvVar {
			return dir
		}
		return ""
	})

	if err != nil {
		t.Fatalf("NewRegistryFromEnv: %v", err)
	}
	if got := sortedIDs(r); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("cluster ids = %v, want [a]", got)
	}
}

func TestNewRegistryFromEnvRejectsAnEmptyClustersDirectory(t *testing.T) {
	_, err := NewRegistryFromEnv(func(key string) string {
		if key == ClustersDirEnvVar {
			return t.TempDir()
		}
		return ""
	})

	if err == nil {
		t.Fatal("an empty clusters directory was accepted, want an error")
	}
}
