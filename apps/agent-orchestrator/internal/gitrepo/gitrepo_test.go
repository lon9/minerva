package gitrepo

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

const taskID = "task-1"

// hermetic keeps the developer's git settings (signing, hooks, default branch) out of the tests.
func hermetic() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
}

// git runs git for the parts of a test that play the hosting service or the workspace.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	cmd.Env = hermetic()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func run(t *testing.T, argv []string) (string, error) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = hermetic()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	store    *Store
	upstream string
	remote   codehost.Remote
	volume   string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	upstream := filepath.Join(t.TempDir(), "upstream")
	git(t, "", "init", "--quiet", "--initial-branch=trunk", upstream)
	write(t, filepath.Join(upstream, "a.txt"), "one\n", 0o644)
	git(t, upstream, "add", "-A")
	git(t, upstream, "commit", "--quiet", "-m", "one")

	volume := t.TempDir()
	store, err := New(volume, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return fixture{store: store, upstream: upstream, remote: codehost.Remote{URL: upstream, Token: "tok-secret"}, volume: volume}
}

func (f fixture) sync(t *testing.T) Base {
	t.Helper()
	base, err := f.store.Sync(context.Background(), f.remote)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func (f fixture) bundlePath() string {
	return filepath.Join(f.volume, "tasks", taskID, BundleName)
}

// workspace runs the commands a workspace runs, with local directories for its mounts.
func (f fixture) workspace(t *testing.T, base Base, change func(dir string)) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.bundlePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if out, err := run(t, CloneCommand(f.store.SharedRepo(), dir)); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	change(dir)
	if out, err := run(t, PublishCommand(dir, base.Commit, f.bundlePath())); err != nil {
		t.Fatalf("publish: %v\n%s", err, out)
	}
}

func TestSyncMakesAndUpdatesTheSharedRepository(t *testing.T) {
	f := newFixture(t)

	first := f.sync(t)
	if first.Branch != "trunk" || first.Commit != git(t, f.upstream, "rev-parse", "HEAD") {
		t.Errorf("base = %+v", first)
	}

	write(t, filepath.Join(f.upstream, "a.txt"), "two\n", 0o644)
	git(t, f.upstream, "commit", "--quiet", "-am", "two")
	second := f.sync(t)

	if second.Commit != git(t, f.upstream, "rev-parse", "HEAD") {
		t.Errorf("base after update = %+v", second)
	}
	if got := git(t, f.store.SharedRepo(), "symbolic-ref", "HEAD"); got != "refs/heads/trunk" {
		t.Errorf("HEAD = %s", got)
	}
}

func TestSyncRemovesALockLeftByACrashedRun(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	lock := filepath.Join(f.store.SharedRepo(), "refs", "heads", "trunk.lock")
	write(t, lock, "", 0o644)
	old := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.upstream, "a.txt"), "two\n", 0o644)
	git(t, f.upstream, "commit", "--quiet", "-am", "two")

	if got := f.sync(t); got.Commit != git(t, f.upstream, "rev-parse", "HEAD") {
		t.Errorf("base = %+v", got)
	}
}

func TestSyncSendsTheTokenAndDoesNotStoreIt(t *testing.T) {
	// Arrange: a server that records the credential, and a successful sync to inspect.
	var header string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	f := newFixture(t)
	f.sync(t)

	// Act
	_, err := f.store.Sync(context.Background(), codehost.Remote{URL: server.URL + "/o/r.git", Token: "tok-secret"})

	// Assert
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:tok-secret"))
	if header != "Basic "+encoded {
		t.Errorf("Authorization = %q", header)
	}
	if err == nil || strings.Contains(err.Error(), "tok-secret") || strings.Contains(err.Error(), encoded) {
		t.Errorf("err = %v, want one without the token", err)
	}
	walkErr := filepath.WalkDir(f.volume, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err == nil && (strings.Contains(string(content), "tok-secret") || strings.Contains(string(content), encoded)) {
			t.Errorf("token stored in %s", path)
		}
		return err
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
}

func TestResultComesBackThroughABundle(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	f.workspace(t, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644)
		git(t, dir, "commit", "--quiet", "-am", "by the agent")
		write(t, filepath.Join(dir, "new.txt"), "left uncommitted\n", 0o644)
	})

	result, err := f.store.Import(context.Background(), taskID, base)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()

	if got := git(t, result.Dir, "show", result.Commit+":a.txt"); got != "changed" {
		t.Errorf("a.txt = %q", got)
	}
	if got := git(t, result.Dir, "show", result.Commit+":new.txt"); got != "left uncommitted" {
		t.Errorf("new.txt = %q", got)
	}
	if got := git(t, result.Dir, "rev-parse", ResultRef); got != result.Commit {
		t.Errorf("%s = %s, want %s", ResultRef, got, result.Commit)
	}
}

func TestNoChanges(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	f.workspace(t, base, func(string) {})

	if _, err := f.store.Import(context.Background(), taskID, base); !errors.Is(err, ErrNoChanges) {
		t.Errorf("err = %v, want ErrNoChanges", err)
	}
}

func TestImportRefusesWhatIsNotAPlainBundle(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, outside, "private\n", 0o644)

	// want names the guard that must refuse: without it, a later step would fail for another
	// reason and hide that the guard is gone.
	cases := map[string]struct {
		plant func(t *testing.T, f fixture)
		want  string
	}{
		"symlink": {want: "open the result", plant: func(t *testing.T, f fixture) {
			if err := os.Symlink(outside, f.bundlePath()); err != nil {
				t.Fatal(err)
			}
		}},
		"fifo": {want: "not a regular file", plant: func(t *testing.T, f fixture) {
			if err := syscall.Mkfifo(f.bundlePath(), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		"directory": {want: "not a regular file", plant: func(t *testing.T, f fixture) {
			git(t, "", "init", "--quiet", "--bare", f.bundlePath())
		}},
		"gitfile pointing at another repository": {want: "not a bundle", plant: func(t *testing.T, f fixture) {
			// The other repository has exactly the ref we ask for, so only the check that
			// this is a bundle keeps it out.
			git(t, f.upstream, "commit", "--quiet", "--allow-empty", "-m", "elsewhere")
			git(t, f.upstream, "update-ref", ResultRef, "HEAD")
			write(t, f.bundlePath(), "gitdir: "+f.upstream+"/.git\n", 0o644)
		}},
		"too large": {want: "larger than", plant: func(t *testing.T, f fixture) {
			write(t, f.bundlePath(), "# v2 git bundle\n", 0o644)
			if err := os.Truncate(f.bundlePath(), MaxBundleBytes+1); err != nil {
				t.Fatal(err)
			}
		}},
		"history not made from the base": {want: "does not descend", plant: func(t *testing.T, f fixture) {
			other := t.TempDir()
			git(t, other, "init", "--quiet")
			git(t, other, "commit", "--quiet", "--allow-empty", "-m", "unrelated")
			git(t, other, "update-ref", ResultRef, "HEAD")
			git(t, other, "bundle", "create", f.bundlePath(), ResultRef)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			base := f.sync(t)
			if err := os.MkdirAll(filepath.Dir(f.bundlePath()), 0o755); err != nil {
				t.Fatal(err)
			}
			c.plant(t, f)

			result, err := f.store.Import(context.Background(), taskID, base)

			result.Close()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one saying %q", err, c.want)
			}
		})
	}
}

// Everything a workspace can leave beside the bundle must stay inert.
func TestImportRunsNothingFromTheResultDirectory(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	f.workspace(t, base, func(dir string) {
		git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "by the agent")
	})
	marker := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\ntouch " + marker + "\n"
	result := filepath.Dir(f.bundlePath())
	for _, hook := range []string{"reference-transaction", "post-checkout", "pre-auto-gc", "post-index-change"} {
		write(t, filepath.Join(result, "hooks", hook), script, 0o755)
		write(t, filepath.Join(result, ".git", "hooks", hook), script, 0o755)
	}
	config := "[core]\n\thooksPath = " + filepath.Join(result, "hooks") + "\n\tfsmonitor = " +
		filepath.Join(result, "hooks", "post-checkout") + "\n"
	write(t, filepath.Join(result, "config"), config, 0o644)
	write(t, filepath.Join(result, ".git", "config"), config, 0o644)
	// The planted script does leave the marker when something runs it.
	if out, err := run(t, []string{filepath.Join(result, "hooks", "post-checkout")}); err != nil {
		t.Fatalf("planted hook: %v\n%s", err, out)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	got, err := f.store.Import(context.Background(), taskID, base)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()

	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Error("something planted by the workspace ran")
	}
}

func TestImportRefusesATaskIDThatIsNotOneDirectory(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	for _, id := range []string{"", ".", "..", "a/b"} {
		if _, err := f.store.Import(context.Background(), id, base); err == nil {
			t.Errorf("id %q accepted", id)
		}
	}
}

func TestNewRefusesRelativeDirectories(t *testing.T) {
	for _, dirs := range [][2]string{{"repo", "/tmp"}, {"/repo", "tmp"}} {
		if _, err := New(dirs[0], dirs[1]); err == nil {
			t.Errorf("New(%q, %q) accepted", dirs[0], dirs[1])
		}
	}
}

func TestSyncRefusesAnEmptyRepository(t *testing.T) {
	f := newFixture(t)
	empty := filepath.Join(t.TempDir(), "empty.git")
	git(t, "", "init", "--quiet", "--bare", empty)

	if _, err := f.store.Sync(context.Background(), codehost.Remote{URL: empty}); err == nil {
		t.Error("an empty repository was accepted")
	}
}

// Another process writes the same shared repository.
func TestWritingTheSharedRepositoryWaitsForTheLockOfAllProcesses(t *testing.T) {
	store, err := New(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	away := errors.New("the lock cannot be had")
	store.LockWith(func(context.Context) (func(), error) { return nil, away })
	ctx := context.Background()

	_, syncErr := store.Sync(ctx, codehost.Remote{})
	keepErr := store.Keep(ctx, codehost.Remote{}, Base{})

	if !errors.Is(syncErr, away) || !errors.Is(keepErr, away) {
		t.Errorf("sync: %v, keep: %v", syncErr, keepErr)
	}
}
