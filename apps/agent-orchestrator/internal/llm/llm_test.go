package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const testKey = "sk-sentinel-llm-key"

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	c := New(server.URL+"/v1/", "qwen-test", testKey, server.Client().Transport)
	c.backoff = time.Millisecond
	return c
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
}

func TestCompleteSendsTheConversationAndReadsToolCalls(t *testing.T) {
	var got map[string]any
	var path, authorization string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path, authorization = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,
			"tool_calls":[{"id":"a","type":"function","function":{"name":"run_command","arguments":"{\"command\":\"ls\"}"}},
			{"id":"b","type":"function","function":{"name":"finish","arguments":"not json"}}]}}],"usage":{"total_tokens":42}}`)
	})

	response, err := c.Complete(context.Background(),
		[]Message{{Role: RoleUser, Content: "hello"}},
		[]Tool{NewTool("run_command", "Runs", json.RawMessage(`{"type":"object"}`))})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v1/chat/completions" || authorization != "Bearer "+testKey {
		t.Errorf("path = %q, authorization = %q", path, authorization)
	}
	if got["model"] != "qwen-test" || len(got["messages"].([]any)) != 1 || len(got["tools"].([]any)) != 1 {
		t.Errorf("request = %v", got)
	}
	calls := response.Message.ToolCalls
	if len(calls) != 2 || calls[0].ID != "a" || calls[0].Function.Name != "run_command" || calls[1].Function.Arguments != "not json" {
		t.Errorf("tool calls = %+v", calls)
	}
	if response.Message.Content != "" || response.TotalTokens != 42 || response.Message.Role != RoleAssistant {
		t.Errorf("response = %+v", response)
	}
}

func TestCompleteReportsNoTokensWhenUsageIsMissing(t *testing.T) {
	c := newTestClient(t, reply(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	response, err := c.Complete(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.TotalTokens != 0 {
		t.Errorf("tokens = %d", response.TotalTokens)
	}
}

func TestCompleteRejectsAnUnusableReply(t *testing.T) {
	for name, body := range map[string]string{
		"not json":   `<html>`,
		"no choices": `{"choices":[]}`,
		"too large":  `{"choices":[{"message":{"content":"` + strings.Repeat("x", maxResponseBytes) + `"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := newTestClient(t, reply(body)).Complete(context.Background(), nil, nil); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestCompleteErrorNeverShowsTheKey(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "bad credential: "+r.Header.Get("Authorization")+strings.Repeat("y", 1<<16))
	})
	_, err := c.Complete(context.Background(), nil, nil)
	if err == nil {
		t.Fatal("want an error")
	}
	if message := err.Error(); strings.Contains(message, testKey) || !strings.Contains(message, "401") || len(message) > 4<<10 {
		t.Errorf("error = %.200q (length %d)", message, len(message))
	}
}

func TestCompleteDoesNotLeakAKeyCutByTheErrorLimit(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, strings.Repeat("z", maxErrorBytes-8)+testKey)
	})
	_, err := c.Complete(context.Background(), nil, nil)
	if err == nil || strings.Contains(err.Error(), testKey[:6]) {
		t.Errorf("error = %v", err)
	}
}

func TestCompleteRetriesRateLimitsAndServerErrors(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"total_tokens":1}}`)
		}
	})
	response, err := c.Complete(context.Background(), nil, nil)
	if err != nil || response.Message.Content != "ok" || calls.Load() != 3 {
		t.Errorf("response = %+v, err = %v, calls = %d", response, err, calls.Load())
	}
}

func TestCompleteGivesUpAfterTheLastAttempt(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	if _, err := c.Complete(context.Background(), nil, nil); fault.KindOf(err) != fault.Temporary || calls.Load() != attempts {
		t.Errorf("err = %v, calls = %d", err, calls.Load())
	}
}

func TestCompleteSaysWhatAFailureMeans(t *testing.T) {
	for code, want := range map[int]fault.Kind{400: fault.Permanent, 401: fault.Credential, 403: fault.Credential} {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		if _, err := c.Complete(context.Background(), nil, nil); err == nil || fault.KindOf(err) != want {
			t.Errorf("%d: err = %v, kind = %d", code, err, fault.KindOf(err))
		}
	}
	server := httptest.NewServer(nil)
	server.Close()
	c := New(server.URL, "m", testKey, nil)
	c.backoff = time.Millisecond
	if _, err := c.Complete(context.Background(), nil, nil); fault.KindOf(err) != fault.Temporary {
		t.Errorf("err = %v", err)
	}
}

func TestCompleteDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Bool
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})
	if _, err := c.Complete(context.Background(), nil, nil); err == nil || followed.Load() {
		t.Errorf("err = %v, followed = %t", err, followed.Load())
	}
}

func TestCompleteStopsWhenTheContextEnds(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
	c.backoff = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := c.Complete(ctx, nil, nil); err == nil || ctx.Err() == nil {
		t.Errorf("err = %v", err)
	}
}

func TestCompleteNamesAConversationThatIsTooLong(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"by its code":    {400, `{"error":{"code":"context_length_exceeded","message":"too long"}}`, ErrContextLimit},
		"of DashScope":   {400, `{"error":{"code":"invalid_parameter_error","message":"<400> InternalError.Algo.InvalidParameter: Range of input length should be [1, 129024]"}}`, ErrContextLimit},
		"by its message": {400, `{"error":{"message":"This model's maximum context length is 8192 tokens."}}`, ErrContextLimit},
		"by its size":    {413, `payload too large`, ErrContextLimit},
		"another 400":    {400, `{"error":{"message":"no such model"}}`, ErrRejected},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				asked.Add(1)
				w.WriteHeader(answer.status)
				_, _ = io.WriteString(w, answer.body+" "+testKey)
			})

			_, err := c.Complete(context.Background(), nil, nil)

			if !errors.Is(err, answer.want) || asked.Load() != 1 || fault.KindOf(err) != fault.Permanent {
				t.Fatalf("asked %d times, err = %v", asked.Load(), err)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("the key is in the error: %v", err)
			}
		})
	}
}
