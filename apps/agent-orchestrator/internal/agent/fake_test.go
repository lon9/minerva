package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

// fakeModel answers with its replies in order and repeats the last one.
type fakeModel struct {
	replies []llm.Response
	err     error
	hang    bool
	seen    [][]llm.Message
}

func (f *fakeModel) Complete(ctx context.Context, messages []llm.Message, _ []llm.Tool) (llm.Response, error) {
	f.seen = append(f.seen, append([]llm.Message(nil), messages...))
	if f.hang {
		<-ctx.Done()
		return llm.Response{}, ctx.Err()
	}
	if f.err != nil {
		return llm.Response{}, f.err
	}
	return f.replies[min(len(f.seen), len(f.replies))-1], nil
}

// last is the newest message the model was given.
func (f *fakeModel) last() string {
	messages := f.seen[len(f.seen)-1]
	return messages[len(messages)-1].Content
}

func call(name string, arguments any) llm.ToolCall {
	raw, ok := arguments.(string)
	if !ok {
		data, _ := json.Marshal(arguments)
		raw = string(data)
	}
	return llm.ToolCall{ID: "id-" + name, Type: "function", Function: llm.FunctionCall{Name: name, Arguments: raw}}
}

func turn(tokens int, calls ...llm.ToolCall) llm.Response {
	return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: calls}, TotalTokens: tokens}
}

var done = turn(1, call("finish", map[string]string{"title": "Fix it", "summary": "Done."}))

func command(line string) llm.ToolCall {
	return call("run_command", map[string]string{"command": line})
}

type fakeWorkspace struct {
	commands [][]string
	timeouts []time.Duration
	offsets  [][2]int64
	// outputs are answered in order; the last repeats.
	outputs    []*workspacev1.GetExecResponse
	outputErrs []error
	startErr   error
	files      map[string][]byte
	readErr    error
	written    []string
}

func exited(code int32, stdout string) *workspacev1.GetExecResponse {
	return &workspacev1.GetExecResponse{
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Exited"}, ExitCode: &code,
		Stdout: stdout, StdoutNextOffset: int64(len(stdout)),
	}
}

func (f *fakeWorkspace) Start(_ context.Context, argv []string, timeout time.Duration) (string, error) {
	f.commands = append(f.commands, argv)
	f.timeouts = append(f.timeouts, timeout)
	return "ex-1", f.startErr
}

func (f *fakeWorkspace) Output(_ context.Context, _ string, stdout, stderr int64, _ time.Duration) (*workspacev1.GetExecResponse, error) {
	f.offsets = append(f.offsets, [2]int64{stdout, stderr})
	if len(f.outputErrs) > 0 {
		err := f.outputErrs[0]
		f.outputErrs = f.outputErrs[1:]
		return nil, err
	}
	if len(f.outputs) == 0 {
		return exited(0, ""), nil
	}
	out := f.outputs[0]
	if len(f.outputs) > 1 {
		f.outputs = f.outputs[1:]
	}
	return out, nil
}

func (f *fakeWorkspace) ReadFile(_ context.Context, path string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	content, ok := f.files[path]
	if !ok {
		return nil, errors.New("no such fake file")
	}
	return content, nil
}

func (f *fakeWorkspace) WriteFile(_ context.Context, path string, content []byte) error {
	f.written = append(f.written, path+"="+string(content))
	return nil
}

func run(t *testing.T, model *fakeModel, workspace *fakeWorkspace, limits Limits) (Outcome, error) {
	t.Helper()
	a := New(model, testContextTokens, Job{Workspace: workspace, Dir: "repo", Limits: limits})
	a.retryDelay = time.Millisecond
	return a.Run(context.Background(), "the issue text")
}

var testLimits = Limits{Steps: 10, Tokens: 1000, Duration: 20 * time.Second}

// testContextTokens is more than the conversations of these tests reach.
const testContextTokens = 100_000
