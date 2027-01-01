package gitrepo

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	volume := t.TempDir()
	store, err := New(volume, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store, filepath.Join(volume, "tasks")
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func age(t *testing.T, path string, by time.Duration) {
	t.Helper()
	old := time.Now().Add(-by)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// The workspace fills the directory: links must not lead the removal elsewhere, and a directory
// it closed to everyone must not stay.
func TestRemoveTakesTheRunDirectoryAndNothingElse(t *testing.T) {
	store, tasks := newStore(t)
	outside := filepath.Join(t.TempDir(), "keep")
	write(t, filepath.Join(outside, "file"), "x", 0o644)
	dir := filepath.Join(tasks, taskID)
	write(t, filepath.Join(dir, "closed", "file"), "x", 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "closed"), 0); err != nil {
		t.Fatal(err)
	}

	if err := store.Remove(taskID); err != nil {
		t.Fatal(err)
	}

	if !gone(dir) {
		t.Error("the run directory is still there")
	}
	if gone(filepath.Join(outside, "file")) {
		t.Error("a file outside was removed through a link")
	}
}

func TestRemoveRefusesATaskIDThatIsNotOneDirectory(t *testing.T) {
	store, tasks := newStore(t)
	write(t, filepath.Join(tasks, "other", "file"), "x", 0o644)
	for _, id := range []string{"", ".", "..", "other/file"} {
		if err := store.Remove(id); err == nil {
			t.Errorf("id %q accepted", id)
		}
	}
	if gone(filepath.Join(tasks, "other", "file")) {
		t.Error("a file was removed")
	}
}

func TestSweepRemovesOnlyOldRunDirectories(t *testing.T) {
	store, tasks := newStore(t)
	old, recent := filepath.Join(tasks, "old"), filepath.Join(tasks, "recent")
	write(t, filepath.Join(old, "file"), "x", 0o644)
	write(t, filepath.Join(recent, "file"), "x", 0o644)
	age(t, old, 2*time.Hour)

	if err := store.Sweep(time.Hour); err != nil {
		t.Fatal(err)
	}

	if !gone(old) || gone(recent) {
		t.Errorf("old gone = %t, recent gone = %t", gone(old), gone(recent))
	}
}

func TestSweepOfAnUnusedVolume(t *testing.T) {
	store, _ := newStore(t)
	if err := store.Sweep(time.Hour); err != nil {
		t.Errorf("err = %v", err)
	}
}

// A deleted workspace's Pod is still stopping for a moment, and can hold the directory.
func TestRemoveWhenFreeTriesAgain(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the permission that makes the removal fail")
	}
	store, tasks := newStore(t)
	dir := filepath.Join(tasks, taskID)
	write(t, filepath.Join(dir, "file"), "x", 0o644)
	// Nothing can be removed from tasks/ until the permission comes back.
	if err := os.Chmod(tasks, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tasks, 0o700) })
	timer := time.AfterFunc(50*time.Millisecond, func() { _ = os.Chmod(tasks, 0o700) })
	defer timer.Stop()

	err := store.RemoveWhenFree(context.Background(), taskID, 10*time.Millisecond, 5*time.Second)

	if err != nil || !gone(dir) {
		t.Errorf("err = %v, gone = %t", err, gone(dir))
	}
}

func TestRemoveWhenFreeGivesUp(t *testing.T) {
	store, _ := newStore(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"after the wait": context.Background(), "when shutting down": cancelled} {
		if err := store.RemoveWhenFree(ctx, "..", time.Millisecond, 10*time.Millisecond); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The workspace can make a chain of directories longer than any path may be, with a closed one at
// the bottom.
func TestRemoveTakesAChainLongerThanAnyPath(t *testing.T) {
	store, tasks := newStore(t)
	dir := filepath.Join(tasks, taskID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("d", 200)
	for range 100 {
		if err := root.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
		child, err := root.OpenRoot(name)
		if err != nil {
			t.Fatal(err)
		}
		_ = root.Close()
		root = child
	}
	if err := root.Mkdir("closed", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("closed/file", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := root.Chmod("closed", 0); err != nil {
		t.Fatal(err)
	}
	_ = root.Close()

	if err := store.Remove(taskID); err != nil {
		t.Fatal(err)
	}

	if !gone(dir) {
		t.Error("the run directory is still there")
	}
}
