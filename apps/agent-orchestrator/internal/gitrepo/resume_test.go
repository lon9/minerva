package gitrepo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func TestRemoteTip(t *testing.T) {
	f := newFixture(t)
	git(t, f.upstream, "branch", "agent/1")
	git(t, f.upstream, "branch", "refs/heads/agent/2")

	for branch, want := range map[string]string{"agent/1": git(t, f.upstream, "rev-parse", "HEAD"), "agent/2": "", "agent/3": ""} {
		if got, err := f.store.RemoteTip(context.Background(), f.remote, branch); err != nil || got != want {
			t.Errorf("%s: tip = %q, err = %v", branch, got, err)
		}
	}
}

// The base of work in progress may have left every branch, and the Volume may be a new one.
func TestWorkGoesOnFromABaseThatIsOnNoBranch(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.upstream, "a.txt"), "two\n", 0o644)
	git(t, f.upstream, "commit", "--quiet", "-am", "two")
	base := Base{Branch: "trunk", Commit: git(t, f.upstream, "rev-parse", "HEAD")}
	git(t, f.upstream, "reset", "--quiet", "--hard", "HEAD~1")
	git(t, f.upstream, "config", "uploadpack.allowAnySHA1InWant", "true")
	f.sync(t)

	// The second time, it is there already.
	for range 2 {
		if err := f.store.Keep(context.Background(), f.remote, base); err != nil {
			t.Fatal(err)
		}
	}

	dir := filepath.Join(t.TempDir(), "clone")
	for _, command := range [][]string{CloneCommand(f.store.SharedRepo(), dir), StartCommand(dir, base.Commit)} {
		if out, err := run(t, command); err != nil {
			t.Fatalf("%v: %v\n%s", command, err, out)
		}
	}
	write(t, filepath.Join(dir, "b.txt"), "new\n", 0o644)
	write(t, filepath.Join(filepath.Dir(f.bundlePath()), "keep"), "", 0o644)
	if out, err := run(t, PublishCommand(dir, base.Commit, f.bundlePath())); err != nil {
		t.Fatalf("publish: %v\n%s", err, out)
	}
	result, err := f.store.Import(context.Background(), taskID, base)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Close()
	if got := git(t, result.Dir, "diff", "--name-only", base.Commit, result.Commit); got != "b.txt" {
		t.Errorf("changed: %q", got)
	}
}

func TestKeepReportsACommitThatIsGone(t *testing.T) {
	f := newFixture(t)
	f.sync(t)
	gone := Base{Branch: "trunk", Commit: "0123456789012345678901234567890123456789"}
	if err := f.store.Keep(context.Background(), f.remote, gone); err == nil {
		t.Error("want error")
	}
}

// Names of repositories and files must not decide what a failure means.
func TestRemoteErrorsAreReadFromGitsOwnWords(t *testing.T) {
	for text, want := range map[string]fault.Kind{
		"git: exit status 128: fatal: repository 'https://h/o/SSL connect.git/' not found":                                         fault.Permanent,
		"git: exit status 1: remote: error: path: Authentication failed.txt\n ! [remote rejected] x\nerror: failed to push to 'u'": fault.Permanent,
		"git: exit status 128: fatal: unable to access 'u': SSL connection timeout":                                                fault.Temporary,
		"git: exit status 1: error: RPC failed; HTTP 502 curl 22 The requested URL returned error: 502\nfatal: x":                  fault.Temporary,
		"git: exit status 128: fatal: Authentication failed for 'u'":                                                               fault.Credential,
	} {
		if got := fault.KindOf(remoteError(errors.New(text))); got != want {
			t.Errorf("%s: kind = %d, want %d", text, got, want)
		}
	}
}

func TestRemoteFailuresAreToldApart(t *testing.T) {
	f := newFixture(t)
	for code, want := range map[int]fault.Kind{401: fault.Credential, 403: fault.Credential, 404: fault.Permanent, 429: fault.Temporary, 503: fault.Temporary} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		_, err := f.store.Sync(context.Background(), codehost.Remote{URL: server.URL + "/o/r.git", Token: "t"})
		server.Close()
		if err == nil || fault.KindOf(err) != want {
			t.Errorf("%d: kind = %d, err = %v", code, fault.KindOf(err), err)
		}
	}
	server := httptest.NewServer(nil)
	server.Close()
	if _, err := f.store.Sync(context.Background(), codehost.Remote{URL: server.URL}); fault.KindOf(err) != fault.Temporary {
		t.Errorf("err = %v", err)
	}
}
