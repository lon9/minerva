package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

// stubAPI plays the Anthropic API: it answers with the tool calls in order and keeps what it is
// sent.
type stubAPI struct {
	url    string
	mu     sync.Mutex
	calls  []stubCall
	bodies []string
}

type stubCall struct {
	name      string
	arguments map[string]any
}

func (s *stubAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies = append(s.bodies, string(body))
	call := s.calls[min(len(s.bodies), len(s.calls))-1]
	arguments, _ := json.Marshal(call.arguments)
	partial, _ := json.Marshal(string(arguments))
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range [][2]string{
		{"message_start", fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_%d","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":5,"output_tokens":1}}}`, len(s.bodies))},
		{"content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_%d","name":"mcp__agent__%s","input":{}}}`, len(s.bodies), call.name)},
		{"content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, partial)},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":20}}`},
		{"message_stop", `{"type":"message_stop"}`},
	} {
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event[0], event[1])
	}
}

// realClaude returns an engine that runs the installed claude program against a stub of the API,
// without an account: the fake program in the other tests cannot tell what the real one does. Set
// TEST_REAL_CLAUDE=1 after changing the version or the flags.
func realClaude(t *testing.T, workspace Workspace, limits Limits, instructions string) (*Claude, *stubAPI) {
	t.Helper()
	if os.Getenv("TEST_REAL_CLAUDE") == "" {
		t.Skip("TEST_REAL_CLAUDE is not set")
	}
	api := &stubAPI{calls: []stubCall{
		{"run_command", map[string]any{"command": "ls", "timeout_seconds": 600}},
		{"finish", map[string]any{"title": "Fix it", "summary": "Done."}},
	}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	api.url = server.URL
	c := NewClaude(ClaudeOptions{
		Program: "claude", Model: "claude-haiku-5-5", CredentialName: "ANTHROPIC_API_KEY", Credential: "not-a-key",
	}, Job{Workspace: workspace, Dir: "repo", Limits: limits, Instructions: instructions})
	c.extraEnvironment = []string{"ANTHROPIC_BASE_URL=" + server.URL}
	return c, api
}

func (s *stubAPI) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.bodies)
}

var finishedInTwoSteps = Outcome{Title: "Fix it", Summary: "Done.", Steps: 2, Tokens: 70}

// Neither the issue nor what the repository holds may make the program read the files beside it.
func TestRealClaudeReadsNothingOfTheApplication(t *testing.T) {
	t.Run("as it is run", func(t *testing.T) { realClaudeReadsNothing(t) })
	// The setting is not documented. Without it, a version may still read what lies in the run's own
	// directory and /etc, but nothing of the Application.
	t.Run("without the setting", func(t *testing.T) { realClaudeReadsNothing(t, "CLAUDE_CODE_DISABLE_ATTACHMENTS=") })
}

func realClaudeReadsNothing(t *testing.T, environment ...string) {
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("sentinel-file-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Stands in for the Application, whose environment holds its credentials.
	application := exec.Command("sleep", "60")
	application.Env = []string{"GITHUB_TOKEN=sentinel-environment"}
	if err := application.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = application.Process.Kill(); _ = application.Wait() }()
	// The version tested does not read environments, confined or not: that they are out of reach is
	// tested in the package confine.
	mentions := fmt.Sprintf("@../mcp.json and @%s and @\"%s\" and @/proc/%d/environ", secret, secret, application.Process.Pid)
	workspace := &fakeWorkspace{outputs: outputsOf("tool output " + mentions)}
	c, api := realClaude(t, workspace, testLimits, "sentinel-instructions "+mentions)
	c.extraEnvironment = append(c.extraEnvironment, environment...)

	outcome, err := c.Run(context.Background(), "Document "+mentions)

	if err != nil || outcome != finishedInTwoSteps || len(workspace.commands) != 1 {
		t.Fatalf("outcome = %+v, commands = %q, err = %v", outcome, workspace.commands, err)
	}
	bodies := api.sent()
	if !strings.Contains(bodies[len(bodies)-1], "tool output") {
		t.Error("the tool's result did not reach the API")
	}
	if !strings.Contains(bodies[0], "sentinel-instructions") || !strings.Contains(bodies[0], "You are a software engineer") {
		t.Error("the model was not given the system message")
	}
	for _, sentinel := range []string{"sentinel-file-content", "sentinel-environment"} {
		if strings.Contains(strings.Join(bodies, ""), sentinel) {
			t.Errorf("%s was read from the Application's side and sent", sentinel)
		}
	}
	if len(environment) == 0 && strings.Contains(strings.Join(bodies, ""), "mcpServers") {
		t.Error("the password of the tools was sent")
	}
	var request struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &request); err != nil {
		t.Fatal(err)
	}
	for _, tool := range request.Tools {
		if !strings.HasPrefix(tool.Name, toolNamePrefix) {
			t.Errorf("the model was offered %q", tool.Name)
		}
	}
	if len(request.Tools) != len(tools) || len(bodies) != 2 {
		t.Errorf("%d tools, %d requests", len(request.Tools), len(bodies))
	}
}

// An issue is text, also when it starts like a command of the program.
func TestRealClaudeGivesTheModelTheIssueAsItIs(t *testing.T) {
	for _, issue := range []string{"/healthz answers 500", "/help", "/clear", "!id", "#note", "-v is ignored"} {
		t.Run(issue, func(t *testing.T) {
			c, api := realClaude(t, &fakeWorkspace{}, testLimits, "")

			outcome, err := c.Run(context.Background(), issue)

			if err != nil || outcome != finishedInTwoSteps {
				t.Fatalf("outcome = %+v, err = %v", outcome, err)
			}
			if !strings.Contains(api.sent()[0], issue) {
				t.Error("the model was not given the issue")
			}
		})
	}
}

type slowWorkspace struct {
	fakeWorkspace
	takes time.Duration
}

func (w *slowWorkspace) Output(ctx context.Context, id string, stdout, stderr int64, wait time.Duration) (*workspacev1.GetExecResponse, error) {
	time.Sleep(w.takes)
	return w.fakeWorkspace.Output(ctx, id, stdout, stderr, wait)
}

// The program gives up on a silent tool after a minute, and after five, unless told otherwise.
// TEST_REAL_CLAUDE_COMMAND is how long the command takes, such as 5m30s.
func TestRealClaudeWaitsForALongCommand(t *testing.T) {
	takes, err := time.ParseDuration(os.Getenv("TEST_REAL_CLAUDE_COMMAND"))
	if err != nil {
		t.Skip("TEST_REAL_CLAUDE_COMMAND is not set")
	}
	workspace := &slowWorkspace{fakeWorkspace: fakeWorkspace{outputs: outputsOf("tool output")}, takes: takes}
	c, api := realClaude(t, workspace, Limits{Steps: 5, Tokens: 1000, Duration: takes + time.Minute}, "")

	outcome, err := c.Run(context.Background(), "issue")

	if err != nil || outcome != finishedInTwoSteps || len(workspace.commands) != 1 {
		t.Fatalf("outcome = %+v, commands = %d, err = %v", outcome, len(workspace.commands), err)
	}
	if bodies := api.sent(); !strings.Contains(bodies[len(bodies)-1], "tool output") {
		t.Error("the model did not get the command's output")
	}
}

func TestRealClaudeReviewsWithTheReadingToolsOnly(t *testing.T) {
	c, api := realClaude(t, &fakeWorkspace{}, testLimits, "")
	c = NewClaude(c.options, Job{Reader: fakeReader{}, Limits: testLimits})
	c.extraEnvironment = []string{"ANTHROPIC_BASE_URL=" + api.url}
	api.calls = []stubCall{{"read_diff", map[string]any{}}, {"submit_review", map[string]any{"findings": []any{}}}}

	outcome, err := c.Run(context.Background(), "the change")

	if err != nil || outcome.Review == nil || len(api.sent()) != 2 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	var request struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := json.Unmarshal([]byte(api.sent()[0]), &request); err != nil {
		t.Fatal(err)
	}
	for _, tool := range request.Tools {
		if !slices.ContainsFunc(reviewTools, func(t llm.Tool) bool { return toolNamePrefix+t.Function.Name == tool.Name }) {
			t.Errorf("the reviewer was offered %q", tool.Name)
		}
	}
	if len(request.Tools) != len(reviewTools) {
		t.Errorf("%d tools", len(request.Tools))
	}
}
