package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/confine"
)

func TestMain(m *testing.M) {
	confine.Main()
	os.Exit(m.Run())
}

func TestRunRejectsWhatItCannotUse(t *testing.T) {
	complete := []string{"-container", "c", "-model", "m"}
	token := map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "t"}
	for name, tc := range map[string]struct {
		args  []string
		env   map[string]string
		issue string
		want  string
	}{
		"no container":    {[]string{"-model", "m"}, token, "x", "-container"},
		"no credential":   {complete, nil, "x", "is required"},
		"two credentials": {complete, map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "t", "ANTHROPIC_API_KEY": "k"}, "x", "only one"},
		"no issue":        {complete, token, " \n", "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			err := run(context.Background(), tc.args, func(k string) string { return tc.env[k] }, strings.NewReader(tc.issue), &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// needsNamespaces skips a test that runs a program confined, where the system makes no
// namespaces for this user: TEST_CONFINE=1 makes that a failure instead, as in internal/confine.
func needsNamespaces(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	cmd, err := confine.Command(context.Background(), confine.Spec{Program: "/bin/sh", Dir: dir}, "-c", "true")
	if err == nil {
		cmd.Dir = dir
		err = cmd.Run()
	}
	if err != nil {
		if os.Getenv("TEST_CONFINE") == "" {
			t.Skipf("no namespaces here: %v", err)
		}
		t.Fatal(err)
	}
}

// A run that fails is a result too.
func TestRunReportsAFailedRun(t *testing.T) {
	needsNamespaces(t)
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\necho broken >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	err := run(context.Background(), []string{"-container", "c", "-model", "m", "-claude", claude},
		func(k string) string { return map[string]string{"ANTHROPIC_API_KEY": "a-key"}[k] }, strings.NewReader("issue"), &out)

	var got report
	if err != nil || json.Unmarshal(out.Bytes(), &got) != nil || got.Finished || !strings.Contains(got.Error, "broken") || got.Limit != "" {
		t.Errorf("report = %s, err = %v", out.String(), err)
	}
}

func TestLimitOfNamesTheLimit(t *testing.T) {
	if got := limitOf(fmt.Errorf("agent: %w", agent.ErrTokenLimit)); got != "tokens" {
		t.Errorf("limit = %q", got)
	}
}

// The review is given what the Application's reviewer is given: the issue and the change.
func TestRunReviewsACommit(t *testing.T) {
	needsNamespaces(t)
	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet")
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one\n")
	git("add", "-A")
	git("commit", "--quiet", "-m", "base")
	base := git("rev-parse", "HEAD")
	write("a.txt", "two\n")
	git("commit", "--quiet", "-am", "sentinel-message")
	// The program fails and repeats what it was given.
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\ncat >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	err := run(context.Background(), []string{"-review", "-repo", repo, "-base", base, "-commit", git("rev-parse", "HEAD"), "-model", "m", "-claude", claude},
		func(k string) string { return map[string]string{"ANTHROPIC_API_KEY": "a-key"}[k] }, strings.NewReader("the-issue"), &out)

	var got report
	if err != nil || json.Unmarshal(out.Bytes(), &got) != nil || got.Finished || got.Findings != nil {
		t.Fatalf("report = %s, err = %v", out.String(), err)
	}
	for _, want := range []string{"# The issue", "the-issue", "changed a.txt", "-one", "+two"} {
		if !strings.Contains(got.Error, want) {
			t.Errorf("%q is not in %q", want, got.Error)
		}
	}
	if strings.Contains(got.Error, "sentinel") {
		t.Errorf("the message of the commit was sent: %q", got.Error)
	}
}
