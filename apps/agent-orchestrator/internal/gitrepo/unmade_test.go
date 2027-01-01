package gitrepo

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

func TestWithoutPutsFilesBackToTheBase(t *testing.T) {
	// Arrange
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644)
		write(t, filepath.Join(dir, "gen/new.txt"), "added\n", 0o644)
		write(t, filepath.Join(dir, "gen/run.sh"), "executable\n", 0o755)
		write(t, filepath.Join(dir, "kept.txt"), "kept\n", 0o644)
		commitAll(t, dir, "work")
	})
	nothing, err := pathmatch.CompileLoose(nil)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := f.store.Squash(context.Background(), result, base, "title", nothing)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Act
	without, restored, err := f.store.Without(ctx, result, base, commit.ID, []string{"a.txt", "gen/new.txt", "gen/run.sh", "gen/absent"})

	// Assert: only plain files are put back.
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.txt", "gen/new.txt"}; !slices.Equal(restored, want) {
		t.Errorf("restored = %v", restored)
	}
	snapshot := f.store.Snapshot(result, base, without)
	before, err := f.store.BaseSnapshot(base).File(ctx, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := snapshot.File(ctx, "a.txt"); err != nil || string(got) != string(before) {
		t.Errorf("a.txt = %q, err = %v", got, err)
	}
	if _, err := snapshot.File(ctx, "gen/new.txt"); err == nil {
		t.Error("the added file is still there")
	}
	if got, err := snapshot.File(ctx, "kept.txt"); err != nil || string(got) != "kept\n" {
		t.Errorf("kept.txt = %q, err = %v", got, err)
	}
}

func TestDiffExceptLeavesFilesOut(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	snapshot := snapshotOf(t, f, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "sentinel-kept\n", 0o644)
		write(t, filepath.Join(dir, ":(glob)*.txt"), "sentinel-left-out\n", 0o644)
		commitAll(t, dir, "work")
	})

	diff, err := snapshot.DiffExcept(context.Background(), []string{":(glob)*.txt"})

	if err != nil || !strings.Contains(diff, "sentinel-kept") || strings.Contains(diff, "sentinel-left-out") {
		t.Errorf("diff = %q, err = %v", diff, err)
	}
}

func TestWithoutLeavesWhatWasNoPlainFile(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.upstream, "gen/a/one"), "1\n", 0o644)
	write(t, filepath.Join(f.upstream, "gen/tool"), "same\n", 0o755)
	commitAll(t, f.upstream, "seed")
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		if err := os.RemoveAll(filepath.Join(dir, "gen")); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "gen/a"), "file now\n", 0o644)
		write(t, filepath.Join(dir, "gen/tool"), "same\n", 0o644)
		commitAll(t, dir, "work")
	})
	nothing, err := pathmatch.CompileLoose(nil)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := f.store.Squash(context.Background(), result, base, "title", nothing)
	if err != nil {
		t.Fatal(err)
	}

	_, restored, err := f.store.Without(context.Background(), result, base, commit.ID, []string{"gen/a", "gen/tool"})

	if err != nil || len(restored) != 0 {
		t.Errorf("restored = %v, err = %v", restored, err)
	}
}
