package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/llm"
)

// scriptedClient replays canned responses and records the requests it saw.
type scriptedClient struct {
	mu        sync.Mutex
	responses []*llm.Response
	requests  []llm.Request
}

func (c *scriptedClient) Complete(ctx context.Context, req llm.Request) (*llm.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.requests = append(c.requests, req)
	if len(c.responses) == 0 {
		return nil, errors.New("scriptedClient: no more responses")
	}
	r := c.responses[0]
	c.responses = c.responses[1:]
	return r, nil
}

func (c *scriptedClient) Stream(ctx context.Context, req llm.Request, _ func(string) error) (*llm.Response, error) {
	return c.Complete(ctx, req)
}

type recordingRunner struct {
	calls  []string
	result string
	err    error
}

func (r *recordingRunner) Run(_ context.Context, name string, _ json.RawMessage) (string, error) {
	r.calls = append(r.calls, name)
	return r.result, r.err
}

func toolCall(id, name string) llm.ToolCall {
	return llm.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(`{}`), Extra: json.RawMessage(`{"sig":"` + id + `"}`)}
}

func toolUse(usage llm.Usage, calls ...llm.ToolCall) *llm.Response {
	return &llm.Response{ToolCalls: calls, StopReason: llm.StopToolUse, Usage: usage}
}

func final(text string, usage llm.Usage) *llm.Response {
	return &llm.Response{Text: text, StopReason: llm.StopEndTurn, Usage: usage}
}

var readTools = []llm.ToolDefinition{{Name: "GetBuild"}, {Name: "GetRelease"}}

func newConfig(c llm.Client, r ToolRunner) Config {
	return Config{Client: c, Model: "m", Tools: readTools, Runner: r, MaxSteps: 5, MaxTokens: 10_000}
}

func userMsg(text string) []llm.Message { return []llm.Message{{Role: llm.RoleUser, Text: text}} }

func TestRun_returnsTextWhenModelAnswersWithoutTools(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{final("done", llm.Usage{InputTokens: 10, OutputTokens: 5})}}

	// Act
	res, err := Run(context.Background(), newConfig(client, &recordingRunner{}), userMsg("why"))

	// Assert
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Text != "done" || res.Steps != 1 || res.Usage.Total() != 15 {
		t.Fatalf("unexpected result %+v", res)
	}
}

func TestRun_executesToolsAndFeedsResultsBackUnchangedCalls(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 10, OutputTokens: 2}, toolCall("c1", "GetBuild"), toolCall("c2", "GetRelease")),
		final("cause", llm.Usage{InputTokens: 20, OutputTokens: 3}),
	}}
	runner := &recordingRunner{result: "phase=FAILED"}

	// Act
	res, err := Run(context.Background(), newConfig(client, runner), userMsg("why"))

	// Assert
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runner.calls) != 2 || res.Steps != 2 || res.Usage.Total() != 35 {
		t.Fatalf("calls=%v result=%+v", runner.calls, res)
	}
	second := client.requests[1].Messages
	// user, assistant(2 calls), tool, tool
	if len(second) != 4 || second[1].Role != llm.RoleAssistant || len(second[1].ToolCalls) != 2 {
		t.Fatalf("history shape wrong: %+v", second)
	}
	if string(second[1].ToolCalls[0].Extra) != `{"sig":"c1"}` {
		t.Fatalf("tool call Extra not round-tripped: %s", second[1].ToolCalls[0].Extra)
	}
	if second[2].ToolCallID != "c1" || second[3].ToolCallID != "c2" || second[2].Text != "<tool_result name=\"GetBuild\">\nphase=FAILED\n</tool_result>" {
		t.Fatalf("tool results wrong: %+v", second[2:])
	}
}

func TestRun_doesNotCallToolOutsideAllowlist(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{}, toolCall("c1", "DeleteApplication")),
		final("ok", llm.Usage{}),
	}}
	runner := &recordingRunner{result: "x"}

	// Act
	_, err := Run(context.Background(), newConfig(client, runner), userMsg("why"))

	// Assert
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("disallowed tool reached the runner: %v", runner.calls)
	}
	tr := client.requests[1].Messages[2]
	if tr.Role != llm.RoleTool || !tr.IsError || tr.ToolCallID != "c1" {
		t.Fatalf("model should receive an error result, got %+v", tr)
	}
}

func TestRun_reportsToolFailureToModelAndContinues(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{}, toolCall("c1", "GetBuild")),
		final("ok", llm.Usage{}),
	}}
	runner := &recordingRunner{err: errors.New("boom")}

	// Act
	res, err := Run(context.Background(), newConfig(client, runner), userMsg("why"))

	// Assert
	if err != nil || res.Text != "ok" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if tr := client.requests[1].Messages[2]; !tr.IsError {
		t.Fatalf("expected IsError tool message, got %+v", tr)
	}
}

func TestRun_stopsWithLimitExceededWhenStepsRunOut(t *testing.T) {
	// Arrange: the model keeps asking for tools forever.
	var rs []*llm.Response
	for range 10 {
		rs = append(rs, toolUse(llm.Usage{InputTokens: 1}, toolCall("c", "GetBuild")))
	}
	client := &scriptedClient{responses: rs}
	cfg := newConfig(client, &recordingRunner{result: "x"})
	cfg.MaxSteps = 3

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("err = %v, want ErrLimitExceeded", err)
	}
	if res == nil || res.Steps != 3 || len(client.requests) != 3 {
		t.Fatalf("res=%+v requests=%d", res, len(client.requests))
	}
}

func TestRun_stopsWithLimitExceededWhenTokensRunOutAndDoesNotRunTools(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{InputTokens: 900, OutputTokens: 200}, toolCall("c1", "GetBuild")),
		final("never", llm.Usage{}),
	}}
	runner := &recordingRunner{result: "x"}
	cfg := newConfig(client, runner)
	cfg.MaxTokens = 1000

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("err = %v, want ErrLimitExceeded", err)
	}
	if len(runner.calls) != 0 || len(client.requests) != 1 || res.Usage.Total() != 1100 {
		t.Fatalf("calls=%v requests=%d usage=%+v", runner.calls, len(client.requests), res.Usage)
	}
}

func TestRun_returnsContextErrorWhenCancelledBeforeFirstCall(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &scriptedClient{responses: []*llm.Response{final("x", llm.Usage{})}}

	// Act
	_, err := Run(ctx, newConfig(client, &recordingRunner{}), userMsg("why"))

	// Assert
	if !errors.Is(err, context.Canceled) || len(client.requests) != 0 {
		t.Fatalf("err=%v requests=%d", err, len(client.requests))
	}
}

func TestRun_stopsBetweenToolCallsWhenCancelled(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{}, toolCall("c1", "GetBuild"), toolCall("c2", "GetRelease")),
	}}
	runner := &cancellingRunner{cancel: cancel}

	// Act
	_, err := Run(ctx, newConfig(client, runner), userMsg("why"))

	// Assert
	if !errors.Is(err, context.Canceled) || runner.n != 1 {
		t.Fatalf("err=%v runs=%d", err, runner.n)
	}
}

type cancellingRunner struct {
	cancel func()
	n      int
}

func (r *cancellingRunner) Run(context.Context, string, json.RawMessage) (string, error) {
	r.n++
	r.cancel()
	return "x", nil
}

func TestRun_propagatesLLMErrors(t *testing.T) {
	// Arrange
	client := &scriptedClient{}

	// Act
	_, err := Run(context.Background(), newConfig(client, &recordingRunner{}), userMsg("why"))

	// Assert
	if err == nil || errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("err = %v, want underlying client error", err)
	}
}

func TestRun_rejectsInvalidConfig(t *testing.T) {
	tests := map[string]func(*Config){
		"no client":       func(c *Config) { c.Client = nil },
		"no model":        func(c *Config) { c.Model = "" },
		"zero steps":      func(c *Config) { c.MaxSteps = 0 },
		"zero tokens":     func(c *Config) { c.MaxTokens = 0 },
		"tools no runner": func(c *Config) { c.Runner = nil },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := newConfig(&scriptedClient{}, &recordingRunner{})
			mutate(&cfg)
			if _, err := Run(context.Background(), cfg, userMsg("x")); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("err = %v, want ErrInvalidConfig", err)
			}
		})
	}
}
