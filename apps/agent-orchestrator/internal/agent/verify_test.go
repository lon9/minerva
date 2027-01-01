package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

// verifier answers with its problems in order and then accepts.
type verifier struct {
	problems []string
	err      error
	seen     []Outcome
}

func (v *verifier) verify(_ context.Context, outcome Outcome) (string, error) {
	v.seen = append(v.seen, outcome)
	if len(v.seen) <= len(v.problems) {
		return v.problems[len(v.seen)-1], nil
	}
	return "", v.err
}

func TestAProblemFoundInTheWorkGoesBackToTheModel(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{done, turn(1, command("fix")), done}}
	workspace := &fakeWorkspace{}
	v := &verifier{problems: []string{"the check failed"}}

	outcome, err := New(model, testContextTokens, Job{Workspace: workspace, Dir: "repo", Limits: testLimits, Verify: v.verify}).
		Run(context.Background(), "issue")

	if err != nil || outcome.Steps != 3 || outcome.Tokens != 3 || len(v.seen) != 2 || v.seen[0].Title != "Fix it" {
		t.Fatalf("outcome = %+v, seen = %+v, err = %v", outcome, v.seen, err)
	}
	told := model.seen[1][len(model.seen[1])-1]
	if told.Role != llm.RoleTool || told.Content != "the check failed" || told.ToolCallID != "id-finish" {
		t.Errorf("the model was told %+v", told)
	}
}

func TestTheLimitsHoldWhileTheWorkIsCorrected(t *testing.T) {
	always := &verifier{problems: make([]string, 100)}
	for i := range always.problems {
		always.problems[i] = "no"
	}
	for name, tt := range map[string]struct {
		limits Limits
		want   error
	}{
		"steps":  {Limits{Steps: 3, Tokens: 1000, Duration: time.Minute}, ErrStepLimit},
		"tokens": {Limits{Steps: 100, Tokens: 3, Duration: time.Minute}, ErrTokenLimit},
	} {
		model := &fakeModel{replies: []llm.Response{done}}
		_, err := New(model, testContextTokens, Job{Workspace: &fakeWorkspace{}, Limits: tt.limits, Verify: always.verify}).Run(context.Background(), "issue")
		if !errors.Is(err, tt.want) || len(model.seen) != 3 {
			t.Errorf("%s: err = %v after %d replies", name, err, len(model.seen))
		}
	}

	hangs := func(ctx context.Context, _ Outcome) (string, error) { <-ctx.Done(); return "", ctx.Err() }
	_, err := New(&fakeModel{replies: []llm.Response{done}}, testContextTokens,
		Job{Workspace: &fakeWorkspace{}, Limits: Limits{Steps: 9, Tokens: 9, Duration: 20 * time.Millisecond}, Verify: hangs}).Run(context.Background(), "issue")
	if !errors.Is(err, ErrTimeLimit) {
		t.Errorf("time: err = %v", err)
	}
}

func TestAnErrorOfTheVerificationEndsTheRun(t *testing.T) {
	boom := errors.New("boom")
	v := &verifier{err: boom}
	model := &fakeModel{replies: []llm.Response{done}}
	if _, err := New(model, testContextTokens, Job{Workspace: &fakeWorkspace{}, Limits: testLimits, Verify: v.verify}).Run(context.Background(), "issue"); !errors.Is(err, boom) || len(model.seen) != 1 {
		t.Errorf("err = %v after %d replies", err, len(model.seen))
	}

	c, _ := fakeClaude(t, "works", &fakeWorkspace{}, testLimits)
	c.verify = (&verifier{err: boom}).verify
	if _, err := c.Run(context.Background(), "issue"); !errors.Is(err, boom) {
		t.Errorf("claude: err = %v", err)
	}
}

func TestClaudeGoesOnAfterAProblem(t *testing.T) {
	c, dir := fakeClaude(t, "finishes twice", &fakeWorkspace{}, testLimits)
	v := &verifier{problems: []string{"the check failed"}}
	c.verify = v.verify

	outcome, err := c.Run(context.Background(), "issue")

	if err != nil || outcome.Steps != 2 || outcome.Tokens != 70 || len(v.seen) != 2 {
		t.Fatalf("outcome = %+v, seen = %d, err = %v", outcome, len(v.seen), err)
	}
	if got := readFile(t, filepath.Join(dir, "result")); got != "the check failed" {
		t.Errorf("claude was told %q", got)
	}
}

func TestTheRepositorysInstructionsAreInTheSystemMessage(t *testing.T) {
	const instructions = "sentinel-instructions: use tabs"
	model := &fakeModel{replies: []llm.Response{done}}
	if _, err := New(model, testContextTokens, Job{Workspace: &fakeWorkspace{}, Limits: testLimits, Instructions: instructions}).Run(context.Background(), "issue"); err != nil {
		t.Fatal(err)
	}
	if got := model.seen[0][0].Content; !strings.HasPrefix(got, systemPrompt) || !strings.HasSuffix(got, instructions) {
		t.Errorf("system message = %q", got)
	}

	c, dir := fakeClaude(t, "works", &fakeWorkspace{}, testLimits)
	c.job.Instructions = instructions
	if _, err := c.Run(context.Background(), "issue"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "system")); got != systemMessage(instructions, false) {
		t.Errorf("claude's system message = %q", got)
	}
	// It is long, and written by others.
	if strings.Contains(readFile(t, filepath.Join(dir, "args")), "sentinel-instructions") {
		t.Error("the instructions are on the command line")
	}
}

// A check has to be followed to its exit code, whatever it prints.
func TestRunInRepositoryFollowsALongOutput(t *testing.T) {
	running := &workspacev1.GetExecResponse{
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS},
		Stdout: strings.Repeat("x", maxReadBytes),
	}
	workspace := &fakeWorkspace{outputs: []*workspacev1.GetExecResponse{running, running, exited(3, "the end")}}

	got, err := RunInRepository(context.Background(), workspace, "repo", "make test", time.Minute)

	if err != nil || got.ExitCode == nil || *got.ExitCode != 3 || got.TimedOut {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	if text := got.Output(); !strings.Contains(text, "the end") || len(text) > 2*(outputHeadBytes+outputTailBytes) {
		t.Errorf("output has %d bytes", len(text))
	}
	if argv := workspace.commands[0]; argv[4] != "./repo" || argv[5] != "make test" || workspace.timeouts[0] != time.Minute {
		t.Errorf("argv = %q", argv)
	}
}

// Only an exit code says that a command succeeded.
func TestRunInRepositoryKeepsAMissingExitCodeApart(t *testing.T) {
	noCode := exited(0, "")
	noCode.ExitCode = nil
	timedOut := exited(0, "")
	timedOut.Status.Phase = commonv1.ResourcePhase_RESOURCE_PHASE_FAILED
	for name, out := range map[string]*workspacev1.GetExecResponse{"no code": noCode, "timed out": timedOut} {
		got, err := RunInRepository(context.Background(), &fakeWorkspace{outputs: []*workspacev1.GetExecResponse{out}}, "repo", "x", time.Minute)
		if err != nil || got.ExitCode != nil || got.TimedOut != (name == "timed out") {
			t.Errorf("%s: result = %+v, err = %v", name, got, err)
		}
	}
}

// A child that stays in the background can keep the output growing after the command's end.
func TestRunInRepositoryKeepsTheTimeLimitItself(t *testing.T) {
	endless := exited(0, "")
	endless.MoreOutput = true
	start := time.Now()

	// So far below zero that nothing is left of the time for the end to be reported.
	got, err := RunInRepository(context.Background(), &fakeWorkspace{outputs: []*workspacev1.GetExecResponse{endless}},
		"repo", "x", 50*time.Millisecond-settleTime)

	if err != nil || !got.TimedOut || got.ExitCode != nil || time.Since(start) > 5*time.Second {
		t.Errorf("result = %+v, err = %v after %s", got, err, time.Since(start))
	}
}
