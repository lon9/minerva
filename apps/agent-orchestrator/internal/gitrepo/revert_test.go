package gitrepo

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// commitUpstream commits one file on the default branch, as a merge would, and returns the commit.
func (f fixture) commitUpstream(t *testing.T, name, content, message string) string {
	t.Helper()
	write(t, filepath.Join(f.upstream, name), content, 0o644)
	git(t, f.upstream, "add", "-A")
	git(t, f.upstream, "commit", "--quiet", "-m", message)
	return git(t, f.upstream, "rev-parse", "HEAD")
}

func TestARevertTakesBackOneCommitAndKeepsLaterOnes(t *testing.T) {
	f := newFixture(t)
	merged := f.commitUpstream(t, "b.txt", "new\n", "the change")
	later := f.commitUpstream(t, "c.txt", "other\n", "somebody else's")

	commit, err := f.store.Revert(context.Background(), f.remote, "trunk", merged, "run1", "Revert: the change")

	if err != nil {
		t.Fatal(err)
	}
	if got := git(t, f.upstream, "rev-parse", "agent/revert-run1"); got != commit {
		t.Errorf("branch = %s, commit = %s", got, commit)
	}
	if got := git(t, f.upstream, "rev-parse", commit+"^"); got != later {
		t.Errorf("parent = %s, want the head of trunk", got)
	}
	if got := git(t, f.upstream, "ls-tree", "--name-only", commit); got != "a.txt\nc.txt" {
		t.Errorf("files = %q", got)
	}
	if got := git(t, f.upstream, "log", "-1", "--format=%s", commit); got != "Revert: the change" {
		t.Errorf("subject = %q", got)
	}
}

func TestARevertIsNotMadeTwice(t *testing.T) {
	f := newFixture(t)
	merged := f.commitUpstream(t, "b.txt", "new\n", "the change")
	first, err := f.store.Revert(context.Background(), f.remote, "trunk", merged, "run1", "Revert")
	if err != nil {
		t.Fatal(err)
	}
	f.commitUpstream(t, "c.txt", "other\n", "later")

	second, err := f.store.Revert(context.Background(), f.remote, "trunk", merged, "run1", "Revert")

	if err != nil || second != first {
		t.Errorf("second = %s, err = %v, want %s", second, err, first)
	}
}

func TestWhatCannotBeRevertedCleanlyIsLeftToAPerson(t *testing.T) {
	for name, then := range map[string]func(f fixture, t *testing.T) string{
		"the file was changed again": func(f fixture, t *testing.T) string {
			merged := f.commitUpstream(t, "a.txt", "two\n", "the change")
			f.commitUpstream(t, "a.txt", "three\n", "later")
			return merged
		},
		"it was taken back already": func(f fixture, t *testing.T) string {
			merged := f.commitUpstream(t, "a.txt", "two\n", "the change")
			f.commitUpstream(t, "a.txt", "one\n", "back")
			return merged
		},
		"it is not on the branch": func(f fixture, t *testing.T) string {
			git(t, f.upstream, "checkout", "--quiet", "-b", "side")
			merged := f.commitUpstream(t, "b.txt", "new\n", "elsewhere")
			git(t, f.upstream, "checkout", "--quiet", "trunk")
			return merged
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			merged := then(f, t)

			_, err := f.store.Revert(context.Background(), f.remote, "trunk", merged, "run1", "Revert")

			if !errors.Is(err, ErrCannotRevert) {
				t.Errorf("err = %v, want ErrCannotRevert", err)
			}
		})
	}
}
