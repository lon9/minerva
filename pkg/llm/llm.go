// Package llm is a provider-neutral client for chat models with tool use.
//
// Callers build a Request from normalized types and receive a normalized
// Response (or a stream of text deltas followed by one). Each adapter maps the
// provider's wire format, errors and usage onto these types; nothing
// provider-specific leaks out.
package llm

import (
	"context"
	"encoding/json"
)

// Role is the author of a Message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	// RoleTool carries the result of a ToolCall back to the model.
	RoleTool Role = "tool"
)

// StopReason says why the model stopped generating.
type StopReason string

const (
	StopEndTurn   StopReason = "end_turn"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
)

// ToolDefinition describes a function the model may call. InputSchema is a JSON
// Schema object for the arguments.
type ToolDefinition struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// ToolCall is a model request to run a tool. Arguments is a JSON object.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
	// Extra is provider-specific data attached to the call (for example Gemini's
	// thought signature). It is opaque: return it unchanged when the call is sent
	// back in history, or the provider may reject the request.
	Extra json.RawMessage
}

// Message is one turn. Assistant turns may carry ToolCalls; a RoleTool turn
// answers exactly one call via ToolCallID.
type Message struct {
	Role       Role
	Text       string
	ToolCalls  []ToolCall
	ToolCallID string
	// IsError marks a RoleTool message whose Text describes a failure.
	IsError bool
}

// Request is one model invocation.
type Request struct {
	Model    string
	System   string
	Messages []Message
	Tools    []ToolDefinition
	// MaxTokens bounds the completion; zero uses DefaultMaxTokens.
	MaxTokens int
	// Temperature is optional; nil leaves the provider default.
	Temperature *float64
}

// DefaultMaxTokens applies when Request.MaxTokens is zero. Anthropic requires an
// explicit limit, so both adapters send one.
const DefaultMaxTokens = 4096

// Usage is token accounting for one call.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// Total is the sum of input and output tokens.
func (u Usage) Total() int { return u.InputTokens + u.OutputTokens }

// Response is the model's reply.
type Response struct {
	Text       string
	ToolCalls  []ToolCall
	StopReason StopReason
	Usage      Usage
}

// Client talks to one provider endpoint with one credential.
type Client interface {
	// Complete performs a single non-streaming call.
	Complete(ctx context.Context, req Request) (*Response, error)
	// Stream calls onText for each text delta as it arrives and returns the
	// assembled Response (including tool calls and usage). An error from onText
	// aborts the stream and is returned.
	Stream(ctx context.Context, req Request, onText func(delta string) error) (*Response, error)
}
