package gitrepo

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

func TestReadBase(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.upstream, "d", "f.txt"), "first\n", 0o644)
	if err := os.Symlink("d/f.txt", filepath.Join(f.upstream, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d", filepath.Join(f.upstream, "dirlink")); err != nil {
		t.Fatal(err)
	}
	git(t, f.upstream, "add", "-A")
	git(t, f.upstream, "commit", "--quiet", "-m", "files")
	base := f.sync(t)
	// What comes later does not count.
	write(t, filepath.Join(f.upstream, "d", "f.txt"), "second\n", 0o644)
	git(t, f.upstream, "commit", "--quiet", "-am", "later")
	f.sync(t)

	read := func(name string, maxBytes int) (string, error) {
		data, err := f.store.ReadBase(context.Background(), base, name, maxBytes)
		return string(data), err
	}
	if got, err := read("d/f.txt", 6); err != nil || got != "first\n" {
		t.Errorf("got %q, err = %v", got, err)
	}
	if _, err := read("d/f.txt", 5); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("too large: err = %v", err)
	}
	for name, want := range map[string]error{
		"none": fs.ErrNotExist, "d/none": fs.ErrNotExist, "dirlink/f.txt": fs.ErrNotExist, "d/*": fs.ErrNotExist, "d/": fs.ErrNotExist,
		"link": ErrNotRegular, "d": ErrNotRegular,
	} {
		if _, err := read(name, 100); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", name, err, want)
		}
	}
}

func TestFindBase(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"AGENTS.md", "web/AGENTS.md", "web/deep/CLAUDE.md", "web/AGENTS.md.txt"} {
		write(t, filepath.Join(f.upstream, name), "x", 0o644)
	}
	git(t, f.upstream, "add", "-A")
	git(t, f.upstream, "commit", "--quiet", "-m", "files")
	base := f.sync(t)

	names := []string{"AGENTS.md", "CLAUDE.md"}
	got, err := f.store.FindBase(context.Background(), base, names, 10)
	if want := []string{"AGENTS.md", "web/AGENTS.md", "web/deep/CLAUDE.md"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, err = %v", got, err)
	}
	if got, err := f.store.FindBase(context.Background(), base, names, 2); err != nil || len(got) != 2 {
		t.Errorf("limited: got %q, err = %v", got, err)
	}
}

// A listing arrives in pieces that end anywhere.
func TestFinderJoinsThePieces(t *testing.T) {
	found := finder{names: []string{"b"}, limit: 5}
	for _, piece := range strings.Split("a/b\x00c\x00b\x00", "") {
		if _, err := found.Write([]byte(piece)); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(found.paths, []string{"a/b", "b"}) {
		t.Errorf("paths = %q", found.paths)
	}
	if _, err := found.Write(make([]byte, 0)); err != nil {
		t.Error(err)
	}
	if _, err := found.Write([]byte(strings.Repeat("x", maxPathBytes+1))); err == nil {
		t.Error("an endless path was accepted")
	}
}

func TestSquashListsTheChanges(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.upstream, "gone.txt"), "a file that is moved\n", 0o644)
	write(t, filepath.Join(f.upstream, "mode.sh"), "x", 0o644)
	git(t, f.upstream, "add", "-A")
	git(t, f.upstream, "commit", "--quiet", "-m", "files")
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644)
		git(t, dir, "mv", "gone.txt", "moved.txt")
		if err := os.Chmod(filepath.Join(dir, "mode.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
	})

	commit, err := f.store.Squash(context.Background(), result, base, "t", pathmatch.Set{})

	want := []Change{{"a.txt", Modified}, {"gone.txt", Deleted}, {"mode.sh", Modified}, {"moved.txt", Added}}
	if err != nil || !slices.Equal(commit.Changes, want) {
		t.Errorf("changes = %v, err = %v", commit.Changes, err)
	}
}

func TestSquashRefusesProtectedFiles(t *testing.T) {
	protected, err := pathmatch.CompileLoose([]string{"scripts/check.sh", "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		change func(t *testing.T, dir string)
		want   error
	}{
		"changed": {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "scripts/check.sh"), "true", 0o644) }, ErrRefused},
		"deleted": {func(t *testing.T, dir string) { git(t, dir, "rm", "-q", "scripts/check.sh") }, ErrRefused},
		"renamed": {func(t *testing.T, dir string) { git(t, dir, "mv", "scripts/check.sh", "x") }, ErrRefused},
		"replaced": {func(t *testing.T, dir string) {
			git(t, dir, "rm", "-q", "-r", "scripts")
			write(t, filepath.Join(dir, "scripts"), "x", 0o644)
		}, ErrRefused},
		"its twin": {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "scripts/Check.sh"), "x", 0o644) }, ErrRefused},
		"below":    {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "deploy/a/b"), "x", 0o644) }, ErrRefused},
		"beside":   {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "scripts/other.sh"), "x", 0o644) }, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			write(t, filepath.Join(f.upstream, "scripts", "check.sh"), "go test", 0o644)
			git(t, f.upstream, "add", "-A")
			git(t, f.upstream, "commit", "--quiet", "-m", "check")
			base := f.sync(t)
			result := f.imported(t, base, func(dir string) { tt.change(t, dir) })

			if _, err := f.store.Squash(context.Background(), result, base, "t", protected); !errors.Is(err, tt.want) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// The commit that is pushed is the one that arrives in the workspace for the checks.
func TestHandOverBringsTheCommitToAnotherWorkspace(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) { write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644) })
	commit, err := f.store.Squash(context.Background(), result, base, "t", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}
	tasks := filepath.Join(f.volume, "tasks", "check-1")
	if err := os.MkdirAll(tasks, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := f.store.HandOver(context.Background(), "check-1", result, base, commit.ID); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "repo")
	bundle := filepath.Join(tasks, HandOverName)
	for _, command := range [][]string{CloneCommand(f.store.SharedRepo(), dir), CheckoutCommand(dir, bundle, commit.ID)} {
		if out, err := run(t, command); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if got := git(t, dir, "rev-parse", "HEAD"); got != commit.ID {
		t.Errorf("HEAD = %s, want %s", got, commit.ID)
	}
	if got := git(t, dir, "status", "--porcelain"); got != "" {
		t.Errorf("status = %q", got)
	}
	// Nothing is written over or through what is there.
	if err := f.store.HandOver(context.Background(), "check-1", result, base, commit.ID); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second time: err = %v", err)
	}
	if err := f.store.HandOver(context.Background(), "../x", result, base, commit.ID); err == nil {
		t.Error("a path was accepted as a task id")
	}
}

// What the first attempt left must not pass for the second one's work.
func TestPublishLeavesNoOldBundle(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	f.workspace(t, base, func(dir string) { write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644) })
	f.workspace(t, base, func(string) {})

	if _, err := f.store.Import(context.Background(), taskID, base); !errors.Is(err, ErrNoChanges) {
		t.Errorf("err = %v", err)
	}
}
