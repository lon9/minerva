package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

// mktree writes a tree of the entries into repo.
func mktree(t *testing.T, repo string, entries []string) string {
	t.Helper()
	cmd := exec.Command("git", "--git-dir", repo, "mktree")
	cmd.Env = hermetic()
	var input strings.Builder
	for _, entry := range entries {
		input.WriteString(entry + "\n")
	}
	cmd.Stdin = strings.NewReader(input.String())
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("mktree: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// A tree may name one subtree many times, so that a small bundle holds millions of paths. They
// must not all be listed before the change is refused.
func TestSquashRefusesAHugeTreeWithoutListingIt(t *testing.T) {
	tests := map[string]func(t *testing.T, repo, blob string) string{
		"one subtree repeated": func(t *testing.T, repo, blob string) string {
			var files, dirs []string
			for i := range 1000 {
				files = append(files, fmt.Sprintf("100644 blob %s\tf%04d", blob, i))
			}
			sub := mktree(t, repo, files)
			for i := range 2000 {
				dirs = append(dirs, fmt.Sprintf("040000 tree %s\td%04d", sub, i))
			}
			return mktree(t, repo, dirs)
		},
		"one very wide directory": func(t *testing.T, repo, blob string) string {
			var files []string
			for i := range 40_000 {
				files = append(files, fmt.Sprintf("100644 blob %s\tf%06d", blob, i))
			}
			return mktree(t, repo, files)
		},
		"nested empty directories": func(t *testing.T, repo, _ string) string {
			tree := mktree(t, repo, nil)
			for range 8 {
				var dirs []string
				for i := range 8 {
					dirs = append(dirs, fmt.Sprintf("040000 tree %s\td%d", tree, i))
				}
				tree = mktree(t, repo, dirs)
			}
			return tree
		},
	}
	for name, make := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			base := f.sync(t)
			result := f.imported(t, base, func(dir string) { write(t, filepath.Join(dir, "x"), "x", 0o644) })
			blob := git(t, result.Dir, "rev-parse", result.Commit+":x")
			result.Commit = git(t, result.Dir, "commit-tree", "-p", base.Commit, "-m", "x", make(t, result.Dir, blob))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)

			_, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{})

			runtime.ReadMemStats(&after)
			if !errors.Is(err, ErrRefused) {
				t.Errorf("err = %v, want ErrRefused", err)
			}
			if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
				t.Errorf("%d MiB were allocated", used>>20)
			}
		})
	}
}

// Directories are walked one by one, so a change deep inside them, or a file that becomes a
// directory, is still seen.
func TestSquashSeesChangesBelowDirectories(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "a.txt", "b", "c"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("x", filepath.Join(dir, "a.txt", "b", "c", "link")); err != nil {
			t.Fatal(err)
		}
	})

	if _, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{}); !errors.Is(err, ErrRefused) {
		t.Errorf("err = %v, want ErrRefused", err)
	}
}

// git's helpers inherit its output, and one that stays must not keep the run waiting.
func TestGitDoesNotWaitForAHelperThatStays(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "git"), "#!/bin/sh\nsleep 60 &\nwait\n", 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	store, _ := newStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()

	_, err := store.git(ctx, nil, "version")

	if err == nil || time.Since(start) > 3*gitWaitDelay {
		t.Errorf("err = %v after %s", err, time.Since(start))
	}
}

// Nested directories with long names compress to almost nothing, and every level would keep its
// whole path.
func TestSquashRefusesAPathThatIsTooLong(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) { write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644) })
	blob := git(t, result.Dir, "rev-parse", result.Commit+":a.txt")
	tree := mktree(t, result.Dir, []string{"100644 blob " + blob + "\tx"})
	name := strings.Repeat("n", 4000)
	for range 200 {
		tree = mktree(t, result.Dir, []string{"040000 tree " + tree + "\t" + name})
	}
	result.Commit = git(t, result.Dir, "commit-tree", "-p", base.Commit, "-m", "x", tree)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{})
	runtime.ReadMemStats(&after)

	if !errors.Is(err, ErrRefused) {
		t.Errorf("err = %.200v", err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 20<<20 {
		t.Errorf("allocated %d bytes", used)
	}
}
