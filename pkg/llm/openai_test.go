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

const testKey = "sk-test-key-123"

func newOpenAITestClient(t *testing.T, h http.HandlerFunc) Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := NewOpenAICompatible(Config{
		BaseURL:    srv.URL + "/v1",
		APIKey:     testKey,
		HTTPClient: NewHTTPClient(HTTPOptions{AllowInsecure: true}),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatible: %v", err)
	}
	return c
}

func decodeBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, _ := io.ReadAll(r.Body)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("request body is not JSON: %v\n%s", err, raw)
	}
	return m
}

func TestNewOpenAICompatible_RequiresBaseURLAndKey(t *testing.T) {
	if _, err := NewOpenAICompatible(Config{APIKey: "k"}); err == nil {
		t.Error("missing base_url must be rejected")
	}
	if _, err := NewOpenAICompatible(Config{BaseURL: "https://x.example/v1"}); err == nil {
		t.Error("missing api key must be rejected")
	}
}

func TestOpenAI_Complete_BuildsRequestAndParsesTextReply(t *testing.T) {
	var gotPath, gotAuth string
	var body map[string]any
	c := newOpenAITestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		body = decodeBody(t, r)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
	})
	temp := 0.2

	resp, err := c.Complete(context.Background(), Request{
		Model:       "gpt-x",
		System:      "be brief",
		Messages:    []Message{{Role: RoleUser, Text: "hi"}},
		MaxTokens:   100,
		Temperature: &temp,
	})

	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer "+testKey {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if body["model"] != "gpt-x" || body["max_tokens"] != float64(100) || body["temperature"] != 0.2 {
		t.Errorf("body = %v", body)
	}
	msgs := body["messages"].([]any)
	if first := msgs[0].(map[string]any); first["role"] != "system" || first["content"] != "be brief" {
		t.Errorf("first message = %v, want system prompt", first)
	}
	if resp.Text != "hello" || resp.StopReason != StopEndTurn {
		t.Errorf("resp = %+v", resp)
	}
	if resp.Usage != (Usage{InputTokens: 11, OutputTokens: 3}) {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestOpenAI_Complete_SendsToolsAndToolHistory(t *testing.T) {
	var body map[string]any
	c := newOpenAITestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body = decodeBody(t, r)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	})

	_, err := c.Complete(context.Background(), Request{
		Model: "m",
		Tools: []ToolDefinition{{Name: "get_build", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		Messages: []Message{
			{Role: RoleUser, Text: "why"},
			{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "c1", Name: "get_build", Arguments: json.RawMessage(`{"id":"b1"}`)}}},
			{Role: RoleTool, ToolCallID: "c1", Text: "failed", IsError: true},
		},
	})

	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	tool := body["tools"].([]any)[0].(map[string]any)
	fn := tool["function"].(map[string]any)
	if tool["type"] != "function" || fn["name"] != "get_build" || fn["parameters"] == nil {
		t.Errorf("tool = %v", tool)
	}
	msgs := body["messages"].([]any)
	asst := msgs[1].(map[string]any)
	call := asst["tool_calls"].([]any)[0].(map[string]any)
	if call["id"] != "c1" || call["function"].(map[string]any)["arguments"] != `{"id":"b1"}` {
		t.Errorf("assistant tool call = %v (arguments must be a JSON string)", call)
	}
	result := msgs[2].(map[string]any)
	if result["role"] != "tool" || result["tool_call_id"] != "c1" || !strings.Contains(result["content"].(string), "failed") {
		t.Errorf("tool result = %v", result)
	}
}

func TestOpenAI_Complete_ParsesToolCalls(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c9","type":"function","function":{"name":"get_build","arguments":"{\"id\":\"b1\"}"}}]},"finish_reason":"tool_calls"}]}`)
	})

	resp, err := c.Complete(context.Background(), Request{Model: "m", Messages: []Message{{Role: RoleUser, Text: "x"}}})

	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.StopReason != StopToolUse || len(resp.ToolCalls) != 1 {
		t.Fatalf("resp = %+v", resp)
	}
	tc := resp.ToolCalls[0]
	if tc.ID != "c9" || tc.Name != "get_build" || string(tc.Arguments) != `{"id":"b1"}` {
		t.Errorf("tool call = %+v", tc)
	}
}

func TestOpenAI_Complete_LengthFinishIsMaxTokens(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"cut"},"finish_reason":"length"}]}`)
	})

	resp, err := c.Complete(context.Background(), Request{Model: "m"})

	if err != nil || resp.StopReason != StopMaxTokens {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}

func TestOpenAI_ErrorsMapToKinds(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   ErrorKind
	}{
		{"auth failure", 401, `{"error":{"message":"bad key sk-test-key-123"}}`, KindAuth},
		{"rate limit", 429, `{"error":{"message":"slow down"}}`, KindRateLimit},
		{"context exceeded", 400, `{"error":{"code":"context_length_exceeded","message":"too long"}}`, KindContextExceeded},
		{"server error", 502, `bad gateway`, KindUnavailable},
		{"invalid request", 400, `{"error":{"message":"unknown field"}}`, KindInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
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

func TestOpenAI_RedirectIsAnErrorNotFollowed(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusTemporaryRedirect)
	})

	_, err := c.Complete(context.Background(), Request{Model: "m"})

	if KindOf(err) != KindInvalidRequest || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("err = %v, want invalid_request mentioning the redirect", err)
	}
}

func TestOpenAI_BlockedEndpointIsInvalidRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	c, _ := NewOpenAICompatible(Config{BaseURL: srv.URL, APIKey: testKey}) // default guarded client: loopback is refused

	_, err := c.Complete(context.Background(), Request{Model: "m"})

	if KindOf(err) != KindInvalidRequest {
		t.Fatalf("KindOf = %v (err %v), want invalid_request", KindOf(err), err)
	}
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err should wrap ErrBlockedAddress: %v", err)
	}
}

func TestOpenAI_Stream_AssemblesTextToolCallsAndUsage(t *testing.T) {
	var body map[string]any
	c := newOpenAITestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body = decodeBody(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`{"choices":[{"delta":{"role":"assistant","content":"Hel"}}]}`,
			`{"choices":[{"delta":{"content":"lo"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_build","arguments":"{\"id\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"b1\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":7}}`,
		} {
			_, _ = io.WriteString(w, "data: "+chunk+"\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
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
	if resp.Usage != (Usage{InputTokens: 20, OutputTokens: 7}) {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestOpenAI_Stream_CallbackErrorAbortsStream(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n")
	})
	stop := errors.New("stop")

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return stop })

	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the callback error", err)
	}
}

func TestOpenAI_Stream_MidStreamErrorIsClassified(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"rate limited\",\"type\":\"rate_limit_exceeded\",\"code\":\"rate_limit_exceeded\"}}\n\n")
	})

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return nil })

	if KindOf(err) != KindRateLimit {
		t.Fatalf("KindOf = %v (err %v), want rate_limit", KindOf(err), err)
	}
}

func TestOpenAI_Stream_HTTPErrorBeforeStream(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return nil })

	if KindOf(err) != KindAuth {
		t.Fatalf("KindOf = %v, want auth", KindOf(err))
	}
}

func TestOpenAI_Stream_TruncatedStreamIsUnavailable(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n") // no finish_reason, no [DONE]
	})

	_, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return nil })

	if KindOf(err) != KindUnavailable {
		t.Fatalf("KindOf = %v (err %v), want unavailable for a stream cut short", KindOf(err), err)
	}
}

func TestOpenAI_ToolCallExtraContentRoundTripsVerbatim(t *testing.T) {
	const extra = `{"google":{"thought_signature":"sig-abc"}}`
	var second map[string]any
	calls := 0
	c := newOpenAITestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"c1","type":"function","extra_content":`+extra+`,"function":{"name":"f","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
			return
		}
		second = decodeBody(t, r)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"done"},"finish_reason":"stop"}]}`)
	})

	first, err := c.Complete(context.Background(), Request{Model: "m"})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	_, err = c.Complete(context.Background(), Request{Model: "m", Messages: []Message{
		{Role: RoleAssistant, ToolCalls: first.ToolCalls},
		{Role: RoleTool, ToolCallID: "c1", Text: "r"},
	}})

	if err != nil {
		t.Fatalf("second: %v", err)
	}
	sent := second["messages"].([]any)[0].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	got, _ := json.Marshal(sent["extra_content"])
	if string(got) != extra {
		t.Fatalf("extra_content = %s, want %s echoed back", got, extra)
	}
}

func TestOpenAI_Stream_ToolCallExtraContentIsCaptured(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","extra_content":{"google":{"thought_signature":"s"}},"function":{"name":"f","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
	})

	resp, err := c.Stream(context.Background(), Request{Model: "m"}, func(string) error { return nil })

	if err != nil || len(resp.ToolCalls) != 1 || string(resp.ToolCalls[0].Extra) != `{"google":{"thought_signature":"s"}}` {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
}
