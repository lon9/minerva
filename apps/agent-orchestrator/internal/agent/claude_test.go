package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/confine"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

const scenarioVariable = "FAKE_CLAUDE_SCENARIO"

// The test binary also plays the claude program: see fakeClaude.
func TestMain(m *testing.M) {
	confine.Main()
	if scenario := os.Getenv(scenarioVariable); scenario != "" {
		os.Exit(playClaude(scenario, os.Getenv("FAKE_CLAUDE_DIR")))
	}
	os.Exit(m.Run())
}

// fakeClaude returns an engine whose program is this test binary, and the directory where that
// program leaves what it was given.
func fakeClaude(t *testing.T, scenario string, workspace Workspace, limits Limits) (*Claude, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	// The engine passes only its own environment on, so the scenario is part of the program.
	script := fmt.Sprintf("#!/bin/sh\n%s='%s' FAKE_CLAUDE_DIR='%s' exec '%s' \"$@\"\n", scenarioVariable, scenario, dir, self)
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c := NewClaude(ClaudeOptions{
		Program: program, Model: "a-model", CredentialName: "CLAUDE_CODE_OAUTH_TOKEN", Credential: "sentinel-credential",
	}, Job{Workspace: workspace, Dir: "repo", Limits: limits})
	c.retryDelay = time.Millisecond
	c.finishGrace = 200 * time.Millisecond
	// Not every system that runs the tests can confine: TestClaudeIsConfined does it.
	c.unconfined = true
	return c, dir
}

func runClaude(t *testing.T, scenario string, workspace *fakeWorkspace, limits Limits) (Outcome, string, error) {
	t.Helper()
	c, dir := fakeClaude(t, scenario, workspace, limits)
	outcome, err := c.Run(context.Background(), "the issue text")
	return outcome, dir, err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestClaudeWorksWithTheToolsUntilItFinishes(t *testing.T) {
	workspace := &fakeWorkspace{outputs: outputsOf("tool output")}

	outcome, dir, err := runClaude(t, "works", workspace, testLimits)
	if err != nil {
		t.Fatal(err)
	}

	// Two replies: 10 in, 5 cached and 20 out, then 1, 30 and 4. The first one's events come twice.
	if outcome != (Outcome{Title: "Fix it", Summary: "Done.", Steps: 2, Tokens: 70}) {
		t.Errorf("outcome = %+v", outcome)
	}
	if len(workspace.commands) != 1 || workspace.commands[0][5] != "go test ./..." {
		t.Errorf("commands = %q", workspace.commands)
	}
	if got := readFile(t, filepath.Join(dir, "result")); !strings.Contains(got, "tool output") {
		t.Errorf("claude was given %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "stdin")); got != issueHeading+"the issue text" {
		t.Errorf("stdin = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "tools")); got != "finish read_file run_command write_file" {
		t.Errorf("tools = %q", got)
	}
}

// The program shares the Application's container, so it must not get the Application's credentials,
// and nothing secret or untrusted may be on its command line.
func TestClaudeIsGivenOnlyWhatItNeeds(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "sentinel-github-token")
	t.Setenv("LLM_API_KEY", "sentinel-llm-key")
	t.Setenv("ANTHROPIC_API_KEY", "sentinel-other-credential")

	_, dir, err := runClaude(t, "works", &fakeWorkspace{}, testLimits)
	if err != nil {
		t.Fatal(err)
	}

	environment := readFile(t, filepath.Join(dir, "env"))
	for _, secret := range []string{"sentinel-github-token", "sentinel-llm-key", "sentinel-other-credential"} {
		if strings.Contains(environment, secret) {
			t.Errorf("the environment has %s", secret)
		}
	}
	if !strings.Contains(environment, "CLAUDE_CODE_OAUTH_TOKEN=sentinel-credential\n") {
		t.Error("the environment lacks the credential")
	}
	for name := range strings.Lines(environment) {
		if name, _, _ := strings.Cut(name, "="); name == "HOME" || name == "CLAUDE_CONFIG_DIR" {
			if strings.Contains(environment, name+"="+os.Getenv("HOME")+"\n") {
				t.Errorf("%s is the Application's own", name)
			}
		}
	}
	// Without the first, a path after an @ in the issue makes the program read that file.
	for _, setting := range []string{"CLAUDE_CODE_DISABLE_ATTACHMENTS=1", "CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1", "DISABLE_AUTO_COMPACT=1"} {
		if !strings.Contains(environment, setting+"\n") {
			t.Errorf("the environment lacks %s", setting)
		}
	}
	arguments := readFile(t, filepath.Join(dir, "args"))
	for _, unwanted := range []string{"sentinel", "the issue text", "Bearer"} {
		if strings.Contains(arguments, unwanted) {
			t.Errorf("the command line has %q", unwanted)
		}
	}
	args := strings.Split(strings.TrimSuffix(arguments, "\x00"), "\x00")
	for flag, value := range map[string]string{"--tools": "", "--setting-sources": "", "--permission-mode": "dontAsk", "--model": "a-model"} {
		if i := slices.Index(args, flag); i < 0 || args[i+1] != value {
			t.Errorf("%s is not %q in %q", flag, value, args)
		}
	}
	for _, flag := range []string{"--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"} {
		if !slices.Contains(args, flag) {
			t.Errorf("%s is missing", flag)
		}
	}
	if left := readFile(t, filepath.Join(dir, "cwd")); left != "" {
		t.Errorf("the working directory held %q", left)
	}
}

// TEST_CONFINE=1 makes it a failure that this system cannot confine a program.
func TestClaudeIsConfined(t *testing.T) {
	if _, err := CheckClaude(context.Background(), "true"); err != nil && os.Getenv("TEST_CONFINE") == "" {
		t.Skip(err)
	}
	c, dir := fakeClaude(t, "works", &fakeWorkspace{outputs: outputsOf("tool output")}, testLimits)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c.unconfined, c.extraPaths = false, []string{dir, self}

	outcome, err := c.Run(context.Background(), "the issue text")

	if err != nil || outcome.Steps != 2 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	if got := readFile(t, filepath.Join(dir, "pid")); got != "1" {
		t.Errorf("the program is process %s: it sees others", got)
	}
}

func TestCheckClaudeReportsAProgramThatDoesNotRun(t *testing.T) {
	if _, err := CheckClaude(context.Background(), "false"); err == nil {
		t.Error("no error")
	}
}

func TestClaudeRemovesItsFiles(t *testing.T) {
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)

	if _, _, err := runClaude(t, "works", &fakeWorkspace{}, testLimits); err != nil {
		t.Fatal(err)
	}

	left, err := os.ReadDir(temporary)
	if err != nil || len(left) != 0 {
		t.Errorf("left = %v, err = %v", left, err)
	}
}

func TestClaudeToolsNeedTheRunsPassword(t *testing.T) {
	_, dir, err := runClaude(t, "calls without the password", &fakeWorkspace{}, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "statuses")); got != "401 401" {
		t.Errorf("statuses = %q", got)
	}
}

// The work pays for what a failed run used too.
func TestEnginesReportWhatTheyUsed(t *testing.T) {
	var steps, tokens int
	used := func(s, n int) { steps, tokens = steps+s, tokens+n }
	limits := Limits{Steps: 2, Tokens: 1000, Duration: time.Minute}

	c, _ := fakeClaude(t, "never finishes", &fakeWorkspace{}, limits)
	c.job.Used = used
	if _, err := c.Run(context.Background(), "x"); !errors.Is(err, ErrStepLimit) {
		t.Fatalf("err = %v", err)
	}
	// Two replies of 35. A third may have begun when the program was stopped.
	if steps < 2 || steps > 3 || tokens < 70 || tokens > 105 {
		t.Errorf("claude used %d steps and %d tokens", steps, tokens)
	}

	steps, tokens = 0, 0
	model := &fakeModel{replies: []llm.Response{turn(7, command("ls"))}}
	if _, err := New(model, testContextTokens, Job{Workspace: &fakeWorkspace{}, Limits: limits, Used: used}).Run(context.Background(), "x"); !errors.Is(err, ErrStepLimit) {
		t.Fatalf("err = %v", err)
	}
	if steps != 2 || tokens != 14 {
		t.Errorf("the loop used %d steps and %d tokens", steps, tokens)
	}
}

func TestKindOfClaudeFailure(t *testing.T) {
	for text, want := range map[string]fault.Kind{
		"Invalid API key · Fix external API key":             fault.Credential,
		"Failed to authenticate. API Error: 401 {}":          fault.Credential,
		"API Error: 529 Overloaded":                          fault.Temporary,
		"API Error: Unable to connect to API (ECONNREFUSED)": fault.Temporary,
		"You've hit your session limit · resets 3pm":         fault.Temporary,
		"API Error: 400 prompt is too long":                  fault.Permanent,
	} {
		if got := kindOfClaudeFailure("claude failed: " + text); got != want {
			t.Errorf("%s: kind = %d, want %d", text, got, want)
		}
	}
}

func TestClaudeEndsWithAnError(t *testing.T) {
	workspaceGone := &fakeWorkspace{startErr: status.Error(codes.NotFound, "gone")}
	for name, tc := range map[string]struct {
		scenario  string
		workspace *fakeWorkspace
		limits    Limits
		want      error
		text      string
	}{
		"at the step limit":                    {scenario: "never finishes", limits: Limits{Steps: 3, Tokens: 1000, Duration: time.Minute}, want: ErrStepLimit},
		"at the token limit":                   {scenario: "never finishes", limits: Limits{Steps: 100, Tokens: 60, Duration: time.Minute}, want: ErrTokenLimit},
		"at the time limit":                    {scenario: "hangs", limits: Limits{Steps: 10, Tokens: 1000, Duration: 300 * time.Millisecond}, want: ErrTimeLimit},
		"when it stops without finishing":      {scenario: "only talks", limits: testLimits, want: ErrNotFinished},
		"when it reports a failure":            {scenario: "fails", limits: testLimits, text: "Invalid API key"},
		"when it cannot start":                 {scenario: "exits", limits: testLimits, text: "cannot start"},
		"when the subscription is used up":     {scenario: "waits for the usage limit", limits: testLimits, want: ErrUsageLimit},
		"when it reports no tokens":            {scenario: "reports no usage", limits: testLimits, want: ErrNoUsage},
		"when a reply is not counted":          {scenario: "replies outside the stream", limits: testLimits, want: ErrNoUsage},
		"when a line has no end":               {scenario: "prints without end", limits: testLimits, text: "too long"},
		"when the workspace is gone":           {scenario: "works", workspace: workspaceGone, limits: testLimits, text: "use the workspace"},
		"when an invalid finish takes a step":  {scenario: "finishes badly", limits: Limits{Steps: 1, Tokens: 1000, Duration: time.Minute}, want: ErrStepLimit},
		"when it goes on over the token limit": {scenario: "finishes badly", limits: Limits{Steps: 9, Tokens: 10, Duration: time.Minute}, want: ErrTokenLimit},
	} {
		t.Run(name, func(t *testing.T) {
			workspace := tc.workspace
			if workspace == nil {
				workspace = &fakeWorkspace{}
			}

			_, _, err := runClaude(t, tc.scenario, workspace, tc.limits)

			if err == nil || !errors.Is(err, tc.want) && tc.want != nil || !strings.Contains(err.Error(), tc.text) {
				t.Errorf("err = %v, want %v %q", err, tc.want, tc.text)
			}
			if tc.want != ErrTimeLimit && errors.Is(err, ErrTimeLimit) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// The tokens of the reply are already paid for.
func TestClaudeAcceptsAFinishThatPassesTheTokenLimit(t *testing.T) {
	if _, _, err := runClaude(t, "finishes at once", &fakeWorkspace{}, Limits{Steps: 1, Tokens: 1, Duration: time.Minute}); err != nil {
		t.Error(err)
	}
}

func TestClaudeRunsNoToolPastTheTokenLimit(t *testing.T) {
	workspace := &fakeWorkspace{}
	if _, _, err := runClaude(t, "never finishes", workspace, Limits{Steps: 9, Tokens: 1, Duration: time.Minute}); !errors.Is(err, ErrTokenLimit) {
		t.Errorf("err = %v", err)
	}
	if len(workspace.commands) != 0 {
		t.Errorf("commands = %q", workspace.commands)
	}
}

func TestClaudeStopsWhenTheRunIsCancelled(t *testing.T) {
	c, dir := fakeClaude(t, "hangs", &fakeWorkspace{}, testLimits)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "child")); err == nil {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	time.AfterFunc(20*time.Second, cancel)

	_, err := c.Run(ctx, "issue")

	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeLimit) {
		t.Errorf("err = %v", err)
	}
	assertGone(t, dir)
}

// What claude started must not outlive it, however it ends.
func TestClaudeLeavesNoProcessBehind(t *testing.T) {
	for _, scenario := range []string{"hangs", "crashes and leaves a child"} {
		t.Run(scenario, func(t *testing.T) {
			_, dir, err := runClaude(t, scenario, &fakeWorkspace{}, Limits{Steps: 9, Tokens: 1000, Duration: 2 * time.Second})
			if err == nil {
				t.Error("want an error")
			}
			assertGone(t, dir)
		})
	}
}

func assertGone(t *testing.T, dir string) {
	t.Helper()
	pid, err := strconv.Atoi(readFile(t, filepath.Join(dir, "child")))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		// An orphan stays a zombie until the init process collects it.
		state, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil || strings.Contains(string(state), ") Z ") {
			return
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("the child %d still runs", pid)
}

// The credential is removed before the text is cut, so that no part of it is left at the cut.
func TestClaudeReportsNoPartOfTheCredential(t *testing.T) {
	for _, scenario := range []string{"prints the credential", "fails with the credential"} {
		t.Run(scenario, func(t *testing.T) {
			_, _, err := runClaude(t, scenario, &fakeWorkspace{}, testLimits)
			if err == nil || strings.Contains(err.Error(), "sentinel") || strings.Contains(err.Error(), "credential") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestClaudeReportsAMissingProgram(t *testing.T) {
	c := NewClaude(ClaudeOptions{Program: filepath.Join(t.TempDir(), "none")}, Job{Workspace: &fakeWorkspace{}, Dir: "repo", Limits: testLimits})
	if _, err := c.Run(context.Background(), "issue"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v", err)
	}
}
