package agent

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

func runOneCommand(t *testing.T, workspace *fakeWorkspace) string {
	t.Helper()
	model := &fakeModel{replies: []llm.Response{turn(1, command("make")), done}}
	if _, err := run(t, model, workspace, testLimits); err != nil {
		t.Fatal(err)
	}
	return model.last()
}

func TestCommandOutputIsReadToTheEndAndKeepsHeadAndTail(t *testing.T) {
	running := &workspacev1.GetExecResponse{
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}, Stdout: "FIRST" + strings.Repeat("a", 100<<10),
		StdoutNextOffset: 100, Stderr: "warning", StderrNextOffset: 7,
	}
	last := exited(2, strings.Repeat("b", 100<<10)+"LAST")
	last.StdoutNextOffset = 200
	workspace := &fakeWorkspace{outputs: []*workspacev1.GetExecResponse{running, last}}

	result := runOneCommand(t, workspace)

	if !slices.Equal(workspace.offsets, [][2]int64{{0, 0}, {100, 7}}) {
		t.Errorf("offsets = %v", workspace.offsets)
	}
	for _, want := range []string{"exit code: 2", "FIRST", "LAST", "warning", "left out"} {
		if !strings.Contains(result, want) {
			t.Errorf("result lacks %q", want)
		}
	}
	if len(result) > 2*(outputHeadBytes+outputTailBytes)+500 {
		t.Errorf("result length = %d", len(result))
	}
}

func TestCommandThatWritesWithoutEndIsNotFollowed(t *testing.T) {
	endless := &workspacev1.GetExecResponse{
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}, Stdout: strings.Repeat("y\n", 128<<10), MoreOutput: true,
	}
	workspace := &fakeWorkspace{outputs: []*workspacev1.GetExecResponse{endless}}
	result := runOneCommand(t, workspace)
	if len(workspace.offsets) > maxReadBytes/len(endless.Stdout)+1 || !strings.Contains(result, "redirect") {
		t.Errorf("reads = %d, result = %.100q", len(workspace.offsets), result)
	}
}

func TestCommandThatTimedOutIsReported(t *testing.T) {
	workspace := &fakeWorkspace{outputs: []*workspacev1.GetExecResponse{{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "TimedOut"}}}}
	if result := runOneCommand(t, workspace); !strings.Contains(result, "timed out") {
		t.Errorf("result = %q", result)
	}
}

// Reading can be repeated; starting cannot, because it would run the command twice.
func TestCommandReadIsRetriedAndStartIsNot(t *testing.T) {
	transient := status.Error(codes.Unavailable, "try again")
	workspace := &fakeWorkspace{outputErrs: []error{transient, transient}}
	if result := runOneCommand(t, workspace); !strings.Contains(result, "exit code: 0") {
		t.Errorf("result = %q", result)
	}
	if len(workspace.commands) != 1 || len(workspace.offsets) != 3 {
		t.Errorf("starts = %d, reads = %d", len(workspace.commands), len(workspace.offsets))
	}

	workspace = &fakeWorkspace{startErr: transient}
	if result := runOneCommand(t, workspace); !strings.HasPrefix(result, "error:") || len(workspace.commands) != 1 {
		t.Errorf("result = %q, starts = %d", result, len(workspace.commands))
	}
}
