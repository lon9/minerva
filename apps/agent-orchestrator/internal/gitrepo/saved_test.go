package gitrepo

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

// saved has a run change something and keep it, and returns the commit.
func (f fixture) saved(t *testing.T, base Base, workID, file string) string {
	t.Helper()
	result := f.imported(t, base, func(dir string) { write(t, filepath.Join(dir, file), "new\n", 0o644) })
	commit, err := f.store.Squash(context.Background(), result, base, "so far", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveWork(context.Background(), workID, result, base, commit.ID); err != nil {
		t.Fatal(err)
	}
	return commit.ID
}

func TestSavedWorkGoesOnInANewWorkspace(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	commit := f.saved(t, base, "work1", "b.txt")
	next := filepath.Join(f.volume, "tasks", "next")
	if err := os.MkdirAll(next, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := f.store.HandOverSaved("next", "work1", commit); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "clone")
	for _, command := range [][]string{
		CloneCommand(f.store.SharedRepo(), dir), StartCommand(dir, base.Commit),
		CheckoutCommand(dir, filepath.Join(next, HandOverName), commit), StartCommand(dir, commit),
	} {
		if out, err := run(t, command); err != nil {
			t.Fatalf("%v: %v\n%s", command, err, out)
		}
	}
	// What the next run hands in holds both.
	write(t, filepath.Join(dir, "c.txt"), "more\n", 0o644)
	if out, err := run(t, PublishCommand(dir, base.Commit, filepath.Join(next, BundleName))); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	result, err := f.store.Import(context.Background(), "next", base)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	if got := git(t, result.Dir, "diff", "--name-only", base.Commit, result.Commit); got != "b.txt\nc.txt" {
		t.Errorf("changed: %q", got)
	}
}

func TestSavedWorkThatIsGoneIsReported(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	commit := f.saved(t, base, "work1", "b.txt")
	if err := os.MkdirAll(filepath.Join(f.volume, "tasks", "next"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := f.store.HandOverSaved("next", "work1", base.Commit); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("another commit: err = %v", err)
	}
	if err := f.store.HandOverSaved("next", "work2", commit); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("another work: err = %v", err)
	}
	if err := f.store.HandOverSaved("no-directory", "work1", commit); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a Task without its directory: err = %v", err)
	}
	for _, bad := range [][3]string{{"../x", "work1", commit}, {"next", "../work1", commit}, {"next", "work1", "../" + commit}} {
		if err := f.store.HandOverSaved(bad[0], bad[1], bad[2]); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%v: err = %v", bad, err)
		}
	}
}

func TestSavedWorkIsRemovedWhenTheWorkHasEnded(t *testing.T) {
	f := newFixture(t)
	if err := f.store.ForgetWork(unended()); err != nil {
		t.Errorf("nothing saved: %v", err)
	}
	base := f.sync(t)
	f.saved(t, base, "ended", "b.txt")
	f.saved(t, base, "waits", "b.txt")

	if err := f.store.ForgetWork(unended("waits", "queued")); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(filepath.Join(f.volume, savedDir))
	if err != nil || len(entries) != 1 || entries[0].Name() != "waits" {
		t.Errorf("left = %v, err = %v", entries, err)
	}
}

// unended is the list as the store has it.
func unended(ids ...string) func() ([]string, error) {
	return func() ([]string, error) { return ids, nil }
}

// Work can begin and be saved while the list is read.
func TestWorkSavedWhileTheUnendedAreReadIsKept(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	f.saved(t, base, "ended", "b.txt")

	err := f.store.ForgetWork(func() ([]string, error) {
		f.saved(t, base, "begun", "c.txt")
		return nil, nil
	})

	entries, readErr := os.ReadDir(filepath.Join(f.volume, savedDir))
	if err != nil || readErr != nil || len(entries) != 1 || entries[0].Name() != "begun" {
		t.Errorf("left = %v, err = %v, %v", entries, err, readErr)
	}
}
