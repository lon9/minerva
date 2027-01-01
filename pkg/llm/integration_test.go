package llm

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// Real-provider checks. They are skipped unless LLM_IT_API_KEY is set, and the
// key is only ever read from the environment:
//
//	LLM_IT_PROVIDER   openai_compatible (default) or anthropic
//	LLM_IT_BASE_URL   for example https://generativelanguage.googleapis.com/v1beta/openai
//	LLM_IT_API_KEY    the key
//	LLM_IT_MODELS     comma-separated model names
func integrationClient(t *testing.T) (Client, []string) {
	t.Helper()
	key := os.Getenv("LLM_IT_API_KEY")
	if key == "" {
		t.Skip("LLM_IT_API_KEY not set")
	}
	provider := os.Getenv("LLM_IT_PROVIDER")
	if provider == "" {
		provider = ProviderOpenAICompatible
	}
	c, err := New(provider, Config{BaseURL: os.Getenv("LLM_IT_BASE_URL"), APIKey: key})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	models := strings.Split(os.Getenv("LLM_IT_MODELS"), ",")
	if models[0] == "" {
		t.Skip("LLM_IT_MODELS not set")
	}
	return c, models
}

var weatherTool = ToolDefinition{
	Name:        "get_build_status",
	Description: "Returns the status of a build by id.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{"build_id":{"type":"string"}},"required":["build_id"]}`),
}

func TestIntegration_PingAndToolRoundTrip(t *testing.T) {
	c, models := integrationClient(t)
	for _, model := range models {
		t.Run(model, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()

			if err := Ping(ctx, c, model); err != nil {
				t.Fatalf("Ping: %v", err)
			}

			req := Request{
				Model:     model,
				System:    "Use the tool to answer questions about builds.",
				Messages:  []Message{{Role: RoleUser, Text: "What is the status of build b-42?"}},
				Tools:     []ToolDefinition{weatherTool},
				MaxTokens: 1024,
			}
			first, err := c.Complete(ctx, req)
			if err != nil {
				t.Fatalf("Complete: %v", err)
			}
			if len(first.ToolCalls) == 0 {
				t.Fatalf("model did not call the tool: %+v", first)
			}
			call := first.ToolCalls[0]
			if call.Name != weatherTool.Name || !strings.Contains(string(call.Arguments), "b-42") {
				t.Fatalf("unexpected tool call: %+v", call)
			}

			req.Messages = append(req.Messages,
				Message{Role: RoleAssistant, Text: first.Text, ToolCalls: first.ToolCalls},
				Message{Role: RoleTool, ToolCallID: call.ID, Text: `{"phase":"FAILED","reason":"ImagePullBackOff"}`},
			)
			var streamed strings.Builder
			final, err := c.Stream(ctx, req, func(d string) error { streamed.WriteString(d); return nil })
			if err != nil {
				t.Fatalf("Stream: %v", err)
			}
			if final.Text == "" || final.Text != streamed.String() {
				t.Fatalf("stream text mismatch: final=%q streamed=%q", final.Text, streamed.String())
			}
			if final.Usage.Total() == 0 {
				t.Logf("provider reported no usage in stream")
			}
			t.Logf("tool call ok; final answer: %.120s | usage=%+v", final.Text, final.Usage)
		})
	}
}

func TestIntegration_BadKeyIsAuthKind(t *testing.T) {
	_, models := integrationClient(t)
	c, _ := New(ProviderOpenAICompatible, Config{BaseURL: os.Getenv("LLM_IT_BASE_URL"), APIKey: "invalid-key-for-test"})

	err := Ping(context.Background(), c, models[0])

	if k := KindOf(err); k != KindAuth && k != KindInvalidRequest {
		t.Fatalf("KindOf = %v (err %v), want auth", k, err)
	}
}
