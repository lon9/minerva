package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

func TestRunExecutesToolsUntilTheModelFinishes(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(10, command("go test ./...")), done}}
	workspace := &fakeWorkspace{}

	outcome, err := run(t, model, workspace, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != (Outcome{Title: "Fix it", Summary: "Done.", Steps: 2, Tokens: 11}) {
		t.Errorf("outcome = %+v", outcome)
	}
	first := model.seen[0]
	if len(first) != 2 || first[0].Role != llm.RoleSystem || first[1].Role != llm.RoleUser || first[1].Content != "the issue text" {
		t.Errorf("first messages = %+v", first)
	}
	second := model.seen[1]
	if len(second) != 4 || len(second[2].ToolCalls) != 1 || second[3].Role != llm.RoleTool || second[3].ToolCallID != "id-run_command" {
		t.Errorf("second messages = %+v", second)
	}
}

// The model's command is a parameter of a fixed script, and the issue is on no command line.
func TestRunCommandRunsInTheRepository(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(1, command(`echo "$HOME"; ls`)), done}}
	workspace := &fakeWorkspace{}
	if _, err := run(t, model, workspace, testLimits); err != nil {
		t.Fatal(err)
	}
	argv := workspace.commands[0]
	want := []string{"sh", "-c", commandScript, "sh", "./repo", `echo "$HOME"; ls`}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q", argv)
	}
	if workspace.timeouts[0] > defaultCommandTimeout || workspace.timeouts[0] <= 0 {
		t.Errorf("timeout = %s", workspace.timeouts[0])
	}
}

func TestRunCommandTimeoutIsBounded(t *testing.T) {
	ask := func(seconds int) llm.ToolCall {
		return call("run_command", map[string]any{"command": "make", "timeout_seconds": seconds})
	}
	model := &fakeModel{replies: []llm.Response{turn(1, ask(100000), ask(-5)), done}}
	workspace := &fakeWorkspace{}
	if _, err := run(t, model, workspace, Limits{Steps: 5, Tokens: 100, Duration: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if workspace.timeouts[0] != maxCommandTimeout || workspace.timeouts[1] != defaultCommandTimeout {
		t.Errorf("timeouts = %v", workspace.timeouts)
	}

	// Never longer than what is left of the run.
	model = &fakeModel{replies: []llm.Response{turn(1, ask(600)), done}}
	workspace = &fakeWorkspace{}
	if _, err := run(t, model, workspace, Limits{Steps: 5, Tokens: 100, Duration: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if workspace.timeouts[0] > 30*time.Second {
		t.Errorf("timeout = %s", workspace.timeouts[0])
	}
}

func TestRunStopsAtTheStepLimit(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(1, command("ls"))}}
	_, err := run(t, model, &fakeWorkspace{}, Limits{Steps: 3, Tokens: 1000, Duration: time.Minute})
	if !errors.Is(err, ErrStepLimit) || len(model.seen) != 3 {
		t.Errorf("err = %v, calls = %d", err, len(model.seen))
	}
}

func TestRunStopsAtTheTokenLimitBeforeActing(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(60, command("ls"))}}
	workspace := &fakeWorkspace{}
	_, err := run(t, model, workspace, Limits{Steps: 10, Tokens: 100, Duration: time.Minute})
	if !errors.Is(err, ErrTokenLimit) || len(model.seen) != 2 || len(workspace.commands) != 1 {
		t.Errorf("err = %v, calls = %d, commands = %d", err, len(model.seen), len(workspace.commands))
	}
}

// The tokens of the last reply are already paid for.
func TestRunAcceptsFinishThatPassesTheTokenLimit(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(500, done.Message.ToolCalls...)}}
	if _, err := run(t, model, &fakeWorkspace{}, Limits{Steps: 10, Tokens: 100, Duration: time.Minute}); err != nil {
		t.Fatal(err)
	}
}

func TestRunRefusesAProviderThatReportsNoUsage(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(0, command("ls"))}}
	workspace := &fakeWorkspace{}
	if _, err := run(t, model, workspace, testLimits); !errors.Is(err, ErrNoUsage) || len(workspace.commands) != 0 {
		t.Errorf("err = %v", err)
	}
}

func TestRunStopsAtTheTimeLimit(t *testing.T) {
	_, err := run(t, &fakeModel{hang: true}, &fakeWorkspace{}, Limits{Steps: 10, Tokens: 100, Duration: 50 * time.Millisecond})
	if !errors.Is(err, ErrTimeLimit) {
		t.Errorf("err = %v", err)
	}
}

func TestRunStopsWhenItIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := New(&fakeModel{hang: true}, testContextTokens, Job{Workspace: &fakeWorkspace{}, Dir: "repo", Limits: testLimits})
	_, err := a.Run(ctx, "issue")
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeLimit) {
		t.Errorf("err = %v", err)
	}
}

func TestRunReportsAModelFailure(t *testing.T) {
	failure := errors.New("boom")
	if _, err := run(t, &fakeModel{err: failure}, &fakeWorkspace{}, testLimits); !errors.Is(err, failure) {
		t.Errorf("err = %v", err)
	}
}

func TestRunAsksForAToolWhenTheModelOnlyTalks(t *testing.T) {
	talk := llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "I think..."}, TotalTokens: 1}
	model := &fakeModel{replies: []llm.Response{talk, done}}
	if _, err := run(t, model, &fakeWorkspace{}, testLimits); err != nil {
		t.Fatal(err)
	}
	second := model.seen[1]
	if last := second[len(second)-1]; last.Role != llm.RoleUser || !strings.Contains(last.Content, "finish") {
		t.Errorf("last = %+v", last)
	}
}

func TestRunTellsTheModelAboutABadCall(t *testing.T) {
	for name, bad := range map[string]llm.ToolCall{
		"arguments are not JSON": call("run_command", `{"command": "l`),
		"unknown tool":           call("delete_everything", `{}`),
		"empty command":          command("  "),
		"finish without a title": call("finish", map[string]string{"summary": "x"}),
		"title of two lines":     call("finish", map[string]string{"title": "a\nb", "summary": "x"}),
		"title too long":         call("finish", map[string]string{"title": strings.Repeat("a", maxTitleRunes+1), "summary": "x"}),
		"summary too long":       call("finish", map[string]string{"title": "a", "summary": strings.Repeat("a", maxSummaryRunes+1)}),
		"path outside":           call("read_file", map[string]string{"path": "../secret"}),
		"absolute path":          call("read_file", map[string]string{"path": "/etc/passwd"}),
		"path that climbs out":   call("write_file", map[string]string{"path": "a/../../x", "content": ""}),
		"the repository itself":  call("write_file", map[string]string{"path": ".", "content": ""}),
	} {
		t.Run(name, func(t *testing.T) {
			model := &fakeModel{replies: []llm.Response{turn(1, bad), done}}
			workspace := &fakeWorkspace{}
			if _, err := run(t, model, workspace, testLimits); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(model.last(), "error:") {
				t.Errorf("result = %q", model.last())
			}
			if len(workspace.commands)+len(workspace.written) != 0 {
				t.Errorf("the workspace was used: %v %v", workspace.commands, workspace.written)
			}
			// Some providers reject a history that holds invalid JSON.
			history := model.seen[1]
			if arguments := history[2].ToolCalls[0].Function.Arguments; strings.HasSuffix(arguments, `"l`) {
				t.Errorf("arguments in the history = %q", arguments)
			}
		})
	}
}

func TestRunReadsAndWritesFilesInTheRepository(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{
		turn(1, call("write_file", map[string]string{"path": "cmd/./a.go", "content": "package a"})),
		turn(1, call("read_file", map[string]string{"path": "a.txt"})),
		turn(1, call("read_file", map[string]string{"path": "a.bin"})),
		turn(1, call("read_file", map[string]string{"path": "big"})),
		done,
	}}
	workspace := &fakeWorkspace{files: map[string][]byte{
		"repo/a.txt": []byte("hello"),
		"repo/a.bin": {0xff, 0x00},
		"repo/big":   []byte(strings.Repeat("a", maxFileBytesShown*2)),
	}}
	if _, err := run(t, model, workspace, testLimits); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(workspace.written, []string{"repo/cmd/a.go=package a"}) {
		t.Errorf("written = %v", workspace.written)
	}
	result := func(i int) string { m := model.seen[i]; return m[len(m)-1].Content }
	if result(2) != "hello" || !strings.Contains(result(3), "not a text file") {
		t.Errorf("results = %q, %q", result(2), result(3))
	}
	if big := result(4); len(big) > maxFileBytesShown+300 || !strings.Contains(big, "cut") {
		t.Errorf("big file result has length %d", len(big))
	}
}

func TestRunGivesAMissingFileToTheModel(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(1, call("read_file", map[string]string{"path": "x"})), done}}
	workspace := &fakeWorkspace{readErr: status.Error(codes.NotFound, "no such file")}
	if _, err := run(t, model, workspace, testLimits); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(model.last(), "no such file") {
		t.Errorf("result = %q", model.last())
	}
}

func TestRunEndsWhenTheWorkspaceCannotBeUsed(t *testing.T) {
	for name, workspace := range map[string]*fakeWorkspace{
		"no permission":     {startErr: status.Error(codes.PermissionDenied, "denied")},
		"workspace is gone": {startErr: status.Error(codes.NotFound, "no workspace")},
		"command is gone":   {outputErrs: []error{status.Error(codes.NotFound, "no exec")}},
		"not authenticated": {startErr: status.Error(codes.Unauthenticated, "token")},
		"unknown":           {startErr: errors.New("something else")},
	} {
		t.Run(name, func(t *testing.T) {
			model := &fakeModel{replies: []llm.Response{turn(1, command("ls")), done}}
			if _, err := run(t, model, workspace, testLimits); err == nil || len(model.seen) != 1 {
				t.Errorf("err = %v, calls = %d", err, len(model.seen))
			}
		})
	}
}

func TestRunEndsWhenTheWorkspaceKeepsFailing(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(1, command("ls"))}}
	workspace := &fakeWorkspace{startErr: status.Error(codes.FailedPrecondition, "not ready")}
	_, err := run(t, model, workspace, Limits{Steps: 50, Tokens: 1000, Duration: time.Minute})
	if err == nil || errors.Is(err, ErrStepLimit) || len(workspace.commands) != maxWorkspaceFailures {
		t.Errorf("err = %v, starts = %d", err, len(workspace.commands))
	}
}

func TestRunDoesNothingButFinishPastTheTokenLimit(t *testing.T) {
	both := turn(500, command("ls"), done.Message.ToolCalls[0])
	workspace := &fakeWorkspace{}
	_, err := run(t, &fakeModel{replies: []llm.Response{both}}, workspace, Limits{Steps: 10, Tokens: 100, Duration: time.Minute})
	if err != nil || len(workspace.commands) != 0 {
		t.Errorf("err = %v, commands = %v", err, workspace.commands)
	}
}

// Guessing a path wrong is the model's mistake, not a failing workspace.
func TestRunDoesNotGiveUpOnTheModelsMistakes(t *testing.T) {
	read := turn(1, call("read_file", map[string]string{"path": "guess"}))
	for _, code := range []codes.Code{codes.NotFound, codes.InvalidArgument, codes.FailedPrecondition, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			replies := append(slices.Repeat([]llm.Response{read}, maxWorkspaceFailures+1), done)
			workspace := &fakeWorkspace{readErr: status.Error(code, "no")}
			if _, err := run(t, &fakeModel{replies: replies}, workspace, testLimits); err != nil {
				t.Error(err)
			}
		})
	}
}
