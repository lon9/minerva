package gitrepo

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

// published has a run push a change of b.txt to the branch of "run1", and returns the commit.
func (f fixture) published(t *testing.T, base Base) string {
	t.Helper()
	result := f.imported(t, base, func(dir string) { write(t, filepath.Join(dir, "b.txt"), "new\n", 0o644) })
	commit, err := f.store.Squash(context.Background(), result, base, "first", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, "run1"); err != nil {
		t.Fatal(err)
	}
	return commit.ID
}

// The workspace starts from the base here: what it hands in does not know the published commit.
func TestACommitIsAddedToTheBranch(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	first := f.published(t, base)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "b.txt"), "new\n", 0o644)
		write(t, filepath.Join(dir, "c.txt"), "more\n", 0o644)
	})

	result, err := f.store.Extend(context.Background(), result, f.remote, "run1", first)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := f.store.Squash(context.Background(), result, base, "second", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, "run1"); err != nil {
		t.Fatal(err)
	}

	if got := git(t, f.upstream, "log", "--format=%s", base.Commit+"..agent/run1"); got != "second\nfirst" {
		t.Errorf("commits = %q", got)
	}
	// The limits and the rules are for all of it.
	if len(commit.Changes) != 2 {
		t.Errorf("changes = %+v", commit.Changes)
	}
}

func TestNothingNewIsNotCommitted(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	first := f.published(t, base)
	result := f.imported(t, base, func(dir string) { write(t, filepath.Join(dir, "b.txt"), "new\n", 0o644) })
	result, err := f.store.Extend(context.Background(), result, f.remote, "run1", first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Squash(context.Background(), result, base, "second", pathmatch.Set{}); !errors.Is(err, ErrNothingNew) {
		t.Errorf("err = %v", err)
	}
}

func TestSomebodyElsesCommitIsNotOverwritten(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	first := f.published(t, base)
	change := func(dir string) { write(t, filepath.Join(dir, "c.txt"), "more\n", 0o644) }
	result, err := f.store.Extend(context.Background(), f.imported(t, base, change), f.remote, "run1", first)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := f.store.Squash(context.Background(), result, base, "second", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}
	// Somebody pushes between the look and the push.
	git(t, f.upstream, "update-ref", "refs/heads/agent/run1", git(t, f.upstream, "commit-tree", "-p", first, "-m", "by hand", first+"^{tree}"))

	if _, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, "run1"); err == nil {
		t.Error("it was pushed")
	}
	if got := git(t, f.upstream, "log", "-1", "--format=%s", "agent/run1"); got != "by hand" {
		t.Errorf("the branch has %q", got)
	}
	if _, err := f.store.Extend(context.Background(), result, f.remote, "run1", first); !errors.Is(err, ErrBranchMoved) {
		t.Errorf("err = %v", err)
	}
	if _, err := f.store.Refetch(context.Background(), f.remote, "run1", first); !errors.Is(err, ErrBranchMoved) {
		t.Errorf("err = %v", err)
	}
}

func TestAPublishedCommitCanBeSavedAgain(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	first := f.published(t, base)
	result, err := f.store.Refetch(context.Background(), f.remote, "run1", first)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	if err := f.store.SaveWork(context.Background(), "run1", result, base, first); err != nil {
		t.Error(err)
	}
}
