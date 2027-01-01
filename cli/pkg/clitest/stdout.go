package clitest

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// CheckDirectStdout fails when a source file under root uses cmd.OutOrStdout() more or fewer times
// than want says. skip names directories of root that are not searched.
func CheckDirectStdout(t *testing.T, root string, want map[string]int, skip ...string) {
	t.Helper()
	got := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() && slices.Contains(skip, name) {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		source, err := os.ReadFile(path)
		if n := strings.Count(string(source), "OutOrStdout()"); n > 0 {
			got[filepath.ToSlash(name)] = n
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, n := range got {
		if n != want[name] {
			t.Errorf("%s uses OutOrStdout() %d times, want %d: print through cmdutil", name, n, want[name])
		}
	}
	for name := range want {
		if got[name] == 0 {
			t.Errorf("%s no longer uses OutOrStdout(): remove it from the list", name)
		}
	}
}
