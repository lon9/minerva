package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

// snapshotOf commits what change leaves, as a run does, and reads it.
func snapshotOf(t *testing.T, f fixture, base Base, change func(dir string)) Snapshot {
	t.Helper()
	result := f.imported(t, base, change)
	nothing, err := pathmatch.CompileLoose(nil)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := f.store.Squash(context.Background(), result, base, "sentinel-commit-title", nothing)
	if err != nil {
		t.Fatal(err)
	}
	return f.store.Snapshot(result, base, commit.ID)
}

func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "--quiet", "-m", message)
}

func TestASnapshotReadsTheCommit(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	snapshot := snapshotOf(t, f, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "two\n", 0o644)
		write(t, filepath.Join(dir, "sub/b.txt"), "needle here\n", 0o644)
		write(t, filepath.Join(dir, ":(glob)*.txt"), "odd name\n", 0o644)
		commitAll(t, dir, "sentinel-workspace-message")
	})
	ctx := context.Background()

	files, err := snapshot.Files(ctx, "")
	if want := []string{":(glob)*.txt", "a.txt", "sub/b.txt"}; err != nil || !slices.Equal(files, want) {
		t.Errorf("files = %v, err = %v", files, err)
	}
	if files, err = snapshot.Files(ctx, "sub"); err != nil || !slices.Equal(files, []string{"sub/b.txt"}) {
		t.Errorf("files of sub = %v, err = %v", files, err)
	}
	if content, err := snapshot.File(ctx, ":(glob)*.txt"); err != nil || string(content) != "odd name\n" {
		t.Errorf("content = %q, err = %v", content, err)
	}
	found, err := snapshot.Search(ctx, "needle", "")
	if err != nil || found != "sub/b.txt:1:needle here\n" {
		t.Errorf("found = %q, err = %v", found, err)
	}
	if found, err = snapshot.Search(ctx, "--output=/tmp/x", ""); err != nil || found != "" {
		t.Errorf("found = %q, err = %v", found, err)
	}
	diff, err := snapshot.Diff(ctx, "")
	if err != nil || !strings.Contains(diff, "-one") || !strings.Contains(diff, "+two") || !strings.Contains(diff, "+needle here") {
		t.Errorf("diff = %q, err = %v", diff, err)
	}
	// The messages are the author's account of the change, which a reviewer is not to have.
	if strings.Contains(diff, "sentinel") {
		t.Errorf("diff holds a commit message: %q", diff)
	}
	one, err := snapshot.Diff(ctx, "a.txt")
	if err != nil || !strings.Contains(one, "+two") || strings.Contains(one, "needle") {
		t.Errorf("diff of a.txt = %q, err = %v", one, err)
	}
	// A pathspec of git is a name like any other.
	if one, err = snapshot.Diff(ctx, ":(glob)*.txt"); err != nil || !strings.Contains(one, "odd name") || strings.Contains(one, "+two") {
		t.Errorf("diff of the odd name = %q, err = %v", one, err)
	}
}

func TestASnapshotFollowsNoLinkAndStaysInTheRepository(t *testing.T) {
	f := newFixture(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(f.upstream, "link")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.upstream, "big.txt"), strings.Repeat("x", maxOutputBytes+1), 0o644)
	commitAll(t, f.upstream, "link")
	base := f.sync(t)
	snapshot := snapshotOf(t, f, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "two\n", 0o644)
		commitAll(t, dir, "two")
	})
	ctx := context.Background()

	for name, want := range map[string]error{
		"link": ErrNotRegular, "big.txt": ErrTooLarge, "none.txt": fs.ErrNotExist, "../a.txt": fs.ErrNotExist,
		"/etc/passwd": fs.ErrNotExist, "": fs.ErrNotExist, "HEAD:a.txt": fs.ErrNotExist,
	} {
		if content, err := snapshot.File(ctx, name); !errors.Is(err, want) {
			t.Errorf("File(%q) = %d bytes, %v; want %v", name, len(content), err, want)
		}
	}
	if _, err := snapshot.Search(ctx, "x", ""); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v", err)
	}
	tree, err := snapshot.Tree(ctx)
	if err != nil || !commitPattern.MatchString(tree) {
		t.Errorf("tree = %q, err = %v", tree, err)
	}
}

func TestASnapshotTellsWhichContentEachFileHas(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	ctx := context.Background()
	before, err := f.store.BaseSnapshot(base).Entries(ctx)
	if err != nil || len(before) != 1 || before[0].Path != "a.txt" || len(before[0].ID) < 40 {
		t.Fatalf("entries = %v, err = %v", before, err)
	}
	after, err := snapshotOf(t, f, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "two\n", 0o644)
		commitAll(t, dir, "change")
	}).Entries(ctx)

	if err != nil || len(after) != 1 || after[0].ID == before[0].ID {
		t.Errorf("entries = %v, err = %v", after, err)
	}
}

// A large repository's list is longer than what else is read from git.
func TestASnapshotListsTheEntriesOfALargeRepository(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("n", 200)
	for i := range 6000 {
		write(t, filepath.Join(f.upstream, fmt.Sprintf("d%d/%s-%d", i/150, long, i)), "x\n", 0o644)
	}
	commitAll(t, f.upstream, "many")

	entries, err := f.store.BaseSnapshot(f.sync(t)).Entries(context.Background())

	if err != nil || len(entries) != 6001 {
		t.Errorf("%d entries, err = %v", len(entries), err)
	}
}
