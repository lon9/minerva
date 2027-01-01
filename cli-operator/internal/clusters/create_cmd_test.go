package clusters_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClustersCreate_NeedsTheFile(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())

	err := execCommand(t, f, stdout, "clusters", "create")

	if err == nil || !strings.Contains(err.Error(), "file") {
		t.Fatalf("err = %v", err)
	}
}

func TestClustersCreate_RefusesAClusterThatIsNotK3s(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	path := existingClusterConfig(t)

	err := execCommand(t, f, stdout, "clusters", "create", "-f", path)

	if err == nil || !strings.Contains(err.Error(), "distribution") {
		t.Fatalf("err = %v, want the distribution named", err)
	}
}

func TestClustersCreate_ChangesNothingWhenTheConfigIsInvalid(t *testing.T) {
	f, stdout := newTestFactory(t, registeredW3())
	dir := t.TempDir()
	path := filepath.Join(dir, "w3.yaml")
	if err := os.WriteFile(path, []byte("id: w3\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := execCommand(t, f, stdout, "clusters", "create", "-f", path)

	if err == nil {
		t.Fatal("want an error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the directory changed: %v", entries)
	}
}
