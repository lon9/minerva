package llm

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLookupCapability(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		model    string
		wantTool Support
		wantCtx  int
	}{
		{"claude supports tools", ProviderAnthropic, "claude-sonnet-5-5", SupportYes, 200000},
		{"any anthropic model is tool capable", ProviderAnthropic, "claude-anything", SupportYes, 200000},
		{"gpt-4o supports tools", ProviderOpenAICompatible, "gpt-4o-mini", SupportYes, 128000},
		{"o-series supports tools", ProviderOpenAICompatible, "o3", SupportYes, 200000},
		{"instruct completion model has no tools", ProviderOpenAICompatible, "gpt-3.5-turbo-instruct", SupportNo, 0},
		{"embedding model has no tools", ProviderOpenAICompatible, "text-embedding-3-small", SupportNo, 0},
		{"gemini supports tools", ProviderOpenAICompatible, "gemini-3.5-flash-lite", SupportYes, 1000000},
		{"gemma is unverified", ProviderOpenAICompatible, "gemma-4-31b-it", SupportUnknown, 0},
		{"unknown self-hosted model is unverified", ProviderOpenAICompatible, "llama3.1:8b", SupportUnknown, 0},
		{"unknown provider is unverified", "other", "x", SupportUnknown, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := LookupCapability(tt.provider, tt.model)
			if got.ToolUse != tt.wantTool || got.ContextTokens != tt.wantCtx {
				t.Fatalf("got %+v, want tool=%v ctx=%d", got, tt.wantTool, tt.wantCtx)
			}
		})
	}
}

func TestWarnings(t *testing.T) {
	if w := Warnings(ProviderAnthropic, "claude-sonnet-5-5"); len(w) != 0 {
		t.Errorf("supported model warned: %v", w)
	}
	w := Warnings(ProviderOpenAICompatible, "gpt-3.5-turbo-instruct")
	if len(w) != 1 || !strings.Contains(w[0], "does not support tool use") {
		t.Errorf("unsupported model warnings = %v", w)
	}
	w = Warnings(ProviderOpenAICompatible, "llama3.1:8b")
	if len(w) != 1 || !strings.Contains(w[0], "not verified") {
		t.Errorf("unknown model warnings = %v", w)
	}
}

func TestNew_SelectsAdapterByProvider(t *testing.T) {
	c, err := New(ProviderAnthropic, Config{APIKey: "k"})
	if err != nil {
		t.Fatalf("anthropic: %v", err)
	}
	if _, ok := c.(*anthropicClient); !ok {
		t.Errorf("anthropic client type = %T", c)
	}
	c, err = New(ProviderOpenAICompatible, Config{APIKey: "k", BaseURL: "https://x.example/v1"})
	if err != nil {
		t.Fatalf("openai: %v", err)
	}
	if _, ok := c.(*openAIClient); !ok {
		t.Errorf("openai client type = %T", c)
	}
	if _, err := New("bogus", Config{APIKey: "k"}); err == nil {
		t.Error("unknown provider must be rejected")
	}
}

func TestPing_SendsMinimalRequest(t *testing.T) {
	var body map[string]any
	c := newOpenAITestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body = decodeBody(t, r)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"p"},"finish_reason":"length"}]}`)
	})

	if err := Ping(context.Background(), c, "gpt-x"); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if body["max_tokens"] != float64(pingMaxTokens) || body["model"] != "gpt-x" {
		t.Errorf("body = %v", body)
	}
}

func TestPing_PropagatesClassifiedError(t *testing.T) {
	c := newOpenAITestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })

	if err := Ping(context.Background(), c, "m"); KindOf(err) != KindAuth {
		t.Fatalf("err = %v, want auth", err)
	}
}
