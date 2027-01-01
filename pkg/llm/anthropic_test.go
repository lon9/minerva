package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newAnthropicTestClient(t *testing.T, h http.HandlerFunc) Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewAnthropic(Config{
		BaseURL:    srv.URL,
		APIKey:     testKey,
		HTTPClient: NewHTTPClient(HTTPOptions{AllowInsecure: true}),
	})
	if err != nil {
		t.Fatalf("NewAnthropic: %v", err)
	}
	return c
}

func TestNewAnthropic_RequiresKeyAndDefaultsBaseURL(t *testing.T) {
	if _, err := NewAnthropic(Config{}); err == nil {
		t.Error("missing api key must be rejected")
	}
	c, err := NewAnthropic(Config{APIKey: "k"})
	if err != nil {
		t.Fatalf("NewAnthropic: %v", err)
	}
	if got := c.(*anthropicClient).url; got != "https://api.anthropic.com/v1/messages" {
		t.Errorf("default url = %q", got)
	}
}

func TestAnthropic_Complete_BuildsRequestAndParsesTextReply(t *testing.T) {
	var gotPath, gotKey, gotVersion string
	var body map[string]any
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey, gotVersion = r.URL.Path, r.Header.Get("x-api-key"), r.Header.Get("anthropic-version")
		body = decodeBody(t, r)
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":4}}`)
	})

	resp, err := c.Complete(context.Background(), Request{
		Model:    "claude-x",
		System:   "be brief",
		Messages: []Message{{Role: RoleUser, Text: "hi"}},
	})

	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if gotPath != "/v1/messages" || gotKey != testKey || gotVersion == "" {
		t.Errorf("path=%q key=%q version=%q", gotPath, gotKey, gotVersion)
	}
	if body["system"] != "be brief" || body["max_tokens"] != float64(DefaultMaxTokens) {
		t.Errorf("body = %v (system must be top-level, max_tokens always set)", body)
	}
	if resp.Text != "hello" || resp.StopReason != StopEndTurn || resp.Usage != (Usage{InputTokens: 12, OutputTokens: 4}) {
		t.Errorf("resp = %+v", resp)
	}
}

func TestAnthropic_Complete_ToolHistoryMergesResultsIntoOneUserTurn(t *testing.T) {
	var body map[string]any
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body = decodeBody(t, r)
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	})

	_, err := c.Complete(context.Background(), Request{
		Model: "m",
		Tools: []ToolDefinition{{Name: "get_build", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		Messages: []Message{
			{Role: RoleUser, Text: "why"},
			{Role: RoleAssistant, Text: "checking", ToolCalls: []ToolCall{
				{ID: "t1", Name: "get_build", Arguments: json.RawMessage(`{"id":"b1"}`)},
				{ID: "t2", Name: "get_release", Arguments: json.RawMessage(`{"id":"r1"}`)},
			}},
			{Role: RoleTool, ToolCallID: "t1", Text: "build failed"},
			{Role: RoleTool, ToolCallID: "t2", Text: "no release", IsError: true},
		},
	})

	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	tool := body["tools"].([]any)[0].(map[string]any)
	if tool["name"] != "get_build" || tool["input_schema"] == nil {
		t.Errorf("tool = %v", tool)
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3 (consecutive tool results merge into one user turn): %v", len(msgs), msgs)
	}
	asst := msgs[1].(map[string]any)["content"].([]any)
	if asst[0].(map[string]any)["type"] != "text" || asst[1].(map[string]any)["type"] != "tool_use" {
		t.Errorf("assistant blocks = %v", asst)
	}
	if in := asst[1].(map[string]any)["input"].(map[string]any); in["id"] != "b1" {
		t.Errorf("tool_use input must be a JSON object, got %v", in)
	}
	last := msgs[2].(map[string]any)
	if last["role"] != "user" {
		t.Errorf("tool results role = %v, want user", last["role"])
	}
	results := last["content"].([]any)
	r1, r2 := results[0].(map[string]any), results[1].(map[string]any)
	if r1["type"] != "tool_result" || r1["tool_use_id"] != "t1" || r1["is_error"] == true {
		t.Errorf("result 1 = %v", r1)
	}
	if r2["tool_use_id"] != "t2" || r2["is_error"] != true {
		t.Errorf("result 2 = %v", r2)
	}
}

func TestAnthropic_Complete_ParsesToolUse(t *testing.T) {
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"let me look"},{"type":"tool_use","id":"tu1","name":"get_build","input":{"id":"b1"}}],"stop_reason":"tool_use"}`)
	})

	resp, err := c.Complete(context.Background(), Request{Model: "m"})

	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Text != "let me look" || resp.StopReason != StopToolUse || len(resp.ToolCalls) != 1 {
		t.Fatalf("resp = %+v", resp)
	}
	if tc := resp.ToolCalls[0]; tc.ID != "tu1" || tc.Name != "get_build" || string(tc.Arguments) != `{"id":"b1"}` {
		t.Errorf("tool call = %+v", tc)
	}
}

func TestAnthropic_Complete_MaxTokensStop(t *testing.T) {
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"cut"}],"stop_reason":"max_tokens"}`)
	})

	resp, err := c.Complete(context.Background(), Request{Model: "m"})

	if err != nil || resp.StopReason != StopMaxTokens {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

func TestAnthropic_ErrorsMapToKinds(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   ErrorKind
	}{
		{"auth failure", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key sk-test-key-123"}}`, KindAuth},
		{"rate limit", 429, `{"type":"error","error":{"type":"rate_limit_error"}}`, KindRateLimit},
		{"overloaded", 529, `{"type":"error","error":{"type":"overloaded_error"}}`, KindUnavailable},
		{"prompt too long", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 300000 tokens > 200000 maximum"}}`, KindContextExceeded},
		{"invalid request", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`, KindInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newAnthropicTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})

			_, err := c.Complete(context.Background(), Request{Model: "m"})

			if got := KindOf(err); got != tt.want {
				t.Fatalf("KindOf = %v (err %v), want %v", got, err, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), testKey) {
				t.Fatalf("error leaks the api key: %v", err)
			}
		})
	}
}

func TestAnthropic_RedirectIsAnErrorNotFollowed(t *testing.T) {
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
	})

	_, err := c.Complete(context.Background(), Request{Model: "m"})

	if KindOf(err) != KindInvalidRequest || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("err = %v, want invalid_request mentioning the redirect", err)
	}
}

func TestAnthropic_Stream_AssemblesTextToolUseAndUsage(t *testing.T) {
	var body map[string]any
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body = decodeBody(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		events := []struct{ name, data string }{
			{"message_start", `{"type":"message_start","message":{"usage":{"input_tokens":25,"output_tokens":1}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"get_build","input":{}}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"id\":"}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"b1\"}"}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":1}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}`},
			{"message_stop", `{"type":"message_stop"}`},
		}
		for _, e := range events {
			_, _ = io.WriteString(w, "event: "+e.name+"\ndata: "+e.data+"\n\n")
		}
	})
	var deltas []string

	resp, err := c.Stream(context.Background(), Request{Model: "m"}, func(d string) error {
		deltas = append(deltas, d)
		return nil
	})

	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if body["stream"] != true {
		t.Errorf("stream flag = %v", body["stream"])
	}
	if strings.Join(deltas, "|") != "Hel|lo" || resp.Text != "Hello" {
		t.Errorf("deltas=%v text=%q", deltas, resp.Text)
	}
	if resp.StopReason != StopToolUse || len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Arguments) != `{"id":"b1"}` {
		t.Errorf("resp = %+v", resp)
	}
	if resp.Usage != (Usage{InputTokens: 25, OutputTokens: 9}) {
		t.Errorf("usage = %+v (input from message_start, output from message_delta)", resp.Usage)
	}
}

func TestAnthropic_Stream_MidStreamErrorIsClassified(t *testing.T) {
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	})

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return nil })

	if KindOf(err) != KindUnavailable {
		t.Fatalf("KindOf = %v (err %v), want unavailable", KindOf(err), err)
	}
}

func TestAnthropic_Stream_CallbackErrorAbortsStream(t *testing.T) {
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"a\"}}\n\n")
	})
	stop := errors.New("stop")

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return stop })

	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the callback error", err)
	}
}

func TestAnthropic_Stream_TruncatedStreamIsUnavailable(t *testing.T) {
	c := newAnthropicTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"a\"}}\n\n")
	})

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return nil })

	if KindOf(err) != KindUnavailable {
		t.Fatalf("KindOf = %v (err %v), want unavailable for a stream cut short", KindOf(err), err)
	}
}
