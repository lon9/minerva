package clustervalues

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		out = append(out, rel)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWriteGenerated_ReplacesTheGeneratedLayerAndNothingElse(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	put(t, filepath.Join(dir, "shared", "orchestrator.yaml"), "shared")
	put(t, filepath.Join(dir, "w1", "values", "orchestrator.yaml"), "override")
	put(t, filepath.Join(dir, "w1", "bootstrap", "orchestrator.yaml"), "bootstrap")
	put(t, filepath.Join(dir, "w1", "generated", "gone.yaml"), "stale")
	put(t, filepath.Join(dir, "w2", "generated", "orchestrator.yaml"), "other cluster")

	// Act
	err := WriteGenerated(dir, "w1", map[string][]byte{"orchestrator": []byte("a: 1\n"), "traefik": []byte("b: 2\n")})

	// Assert
	if err != nil {
		t.Fatalf("WriteGenerated: %v", err)
	}
	want := []string{
		"shared/orchestrator.yaml",
		"w1/bootstrap/orchestrator.yaml", "w1/generated/orchestrator.yaml", "w1/generated/traefik.yaml", "w1/values/orchestrator.yaml",
		"w2/generated/orchestrator.yaml",
	}
	if got := listFiles(t, dir); !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	for path, content := range map[string]string{
		"w1/generated/orchestrator.yaml": "a: 1\n", "w1/values/orchestrator.yaml": "override", "w2/generated/orchestrator.yaml": "other cluster",
	} {
		if got, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(got) != content {
			t.Errorf("%s = %q (%v), want %q", path, got, err, content)
		}
	}
}

func TestWriteGenerated_CreatesTheClustersDirectoryAndCanRunAgain(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{"traefik": []byte("b: 2\n")}

	for range 2 {
		if err := WriteGenerated(dir, "w3", files); err != nil {
			t.Fatalf("WriteGenerated: %v", err)
		}
	}

	if got := listFiles(t, dir); !slices.Equal(got, []string{"w3/generated/traefik.yaml"}) {
		t.Errorf("files = %v", got)
	}
}

// A name with a separator would be written, or removed, outside the cluster's own layer.
func TestWriteGenerated_RefusesNamesThatLeaveTheLayer(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		id      string
		release string
	}{{"", "traefik"}, {"..", "traefik"}, {"w1/../w2", "traefik"}, {"shared", "traefik"}, {"w1", "../escape"}, {"w1", ""}} {
		if err := WriteGenerated(dir, tc.id, map[string][]byte{tc.release: nil}); err == nil {
			t.Errorf("WriteGenerated(%q, %q) succeeded", tc.id, tc.release)
		}
	}
	if got := listFiles(t, dir); len(got) != 0 {
		t.Errorf("files were written: %v", got)
	}
}
