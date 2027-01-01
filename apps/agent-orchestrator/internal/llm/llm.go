// Package llm is a client for an OpenAI-compatible chat API, with only what the agent loop uses.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

// The roles of a message.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

const (
	// maxResponseBytes bounds one reply.
	maxResponseBytes = 4 << 20
	// maxErrorBytes bounds what of an error reply is reported.
	maxErrorBytes = 2 << 10
	// callTimeout bounds one request.
	callTimeout = 5 * time.Minute
	// attempts is how often a request is sent while the provider is busy or failing.
	attempts = 3
)

// What a provider refused a request for, as far as it can be told.
var (
	// ErrContextLimit is a conversation that is larger than the model takes.
	ErrContextLimit = errors.New("the conversation is larger than the model takes")
	// ErrRejected is a request the provider does not accept, for a reason that is not known.
	ErrRejected = errors.New("the LLM refused the request")
)

// Message is one turn of the conversation.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall is the model asking for a tool.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

// FunctionCall names the tool and gives its arguments: JSON the model wrote, which may be
// invalid.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Tool is one tool offered to the model.
type Tool struct {
	Type     string   `json:"type"`
	Function Function `json:"function"`
}

// Function describes a Tool. Parameters is a JSON Schema.
type Function struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// NewTool returns a function tool.
func NewTool(name, description string, parameters json.RawMessage) Tool {
	return Tool{Type: "function", Function: Function{Name: name, Description: description, Parameters: parameters}}
}

// Response is the model's reply. TotalTokens is zero if the provider did not report it.
type Response struct {
	Message     Message
	TotalTokens int
}

// Client calls one model.
type Client struct {
	url     string
	model   string
	apiKey  string
	http    *http.Client
	backoff time.Duration
}

// New returns a Client. transport is nil for the default one.
func New(baseURL, model, apiKey string, transport http.RoundTripper) *Client {
	return &Client{
		url:    strings.TrimSuffix(baseURL, "/") + "/chat/completions",
		model:  model,
		apiKey: apiKey,
		http: &http.Client{
			Transport: transport,
			Timeout:   callTimeout,
			// The request carries the key: it goes to the configured address only.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		backoff: 5 * time.Second,
	}
}

// retryable marks an answer after which the same request may succeed.
type retryable struct{ error }

func (r retryable) Unwrap() error { return r.error }

// Complete asks the model for the next turn.
func (c *Client) Complete(ctx context.Context, messages []Message, tools []Tool) (Response, error) {
	body, err := json.Marshal(struct {
		Model    string    `json:"model"`
		Messages []Message `json:"messages"`
		Tools    []Tool    `json:"tools,omitempty"`
	}{c.model, messages, tools})
	if err != nil {
		return Response{}, fmt.Errorf("encode the request: %w", err)
	}
	for attempt := 1; ; attempt++ {
		response, err := c.send(ctx, body)
		var again retryable
		if err == nil || attempt == attempts || !errors.As(err, &again) {
			return response, err
		}
		select {
		case <-ctx.Done():
			return Response{}, errors.Join(err, ctx.Err())
		case <-time.After(time.Duration(attempt) * c.backoff):
		}
	}
}

func (c *Client) send(ctx context.Context, body []byte) (Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return Response{}, errors.New("make the LLM request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	res, err := c.http.Do(req)
	if err != nil {
		return Response{}, retryable{fault.Mark(fmt.Errorf("call the LLM: %w", err), fault.Temporary)}
	}
	defer func() { _ = res.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return Response{}, retryable{fault.Mark(fmt.Errorf("read the LLM reply: %w", err), fault.Temporary)}
	}
	if res.StatusCode != http.StatusOK {
		err := fault.Mark(fmt.Errorf("the LLM answered %d: %s", res.StatusCode, c.errorText(data)), fault.OfHTTPStatus(res.StatusCode))
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= http.StatusInternalServerError {
			return Response{}, retryable{err}
		}
		return Response{}, refusal(res.StatusCode, data, err)
	}
	if len(data) > maxResponseBytes {
		return Response{}, fmt.Errorf("the LLM reply is larger than %d bytes", maxResponseBytes)
	}
	return decode(data)
}

// tooLong is in the error of a provider that was sent more than the model takes: the code of OpenAI's API,
// the words of Alibaba Cloud Model Studio, and words that servers of this API share.
var tooLong = [][]byte{
	[]byte("context_length_exceeded"),
	[]byte("Range of input length should be"),
	[]byte("maximum context length"),
}

// refusal adds to err what the provider's answer says about why.
func refusal(status int, data []byte, err error) error {
	says := func(words []byte) bool { return bytes.Contains(data, words) }
	switch {
	case status == http.StatusRequestEntityTooLarge, status == http.StatusBadRequest && slices.ContainsFunc(tooLong, says):
		return fmt.Errorf("%w: %w", ErrContextLimit, err)
	case status == http.StatusBadRequest:
		return fmt.Errorf("%w: %w", ErrRejected, err)
	}
	return err
}

// errorText is the start of an error reply, without the key. The key is removed before the text is
// cut, so that no part of it is left at the end.
func (c *Client) errorText(data []byte) string {
	text := string(data)
	if c.apiKey != "" {
		text = strings.ReplaceAll(text, c.apiKey, "[redacted]")
	}
	if len(text) > maxErrorBytes {
		text = text[:maxErrorBytes]
	}
	return strings.TrimSpace(text)
}

func decode(data []byte) (Response, error) {
	var reply struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return Response{}, fmt.Errorf("decode the LLM reply: %w", err)
	}
	if len(reply.Choices) == 0 {
		return Response{}, errors.New("the LLM reply has no choices")
	}
	message := reply.Choices[0].Message
	message.Role = RoleAssistant
	return Response{Message: message, TotalTokens: reply.Usage.TotalTokens}, nil
}
