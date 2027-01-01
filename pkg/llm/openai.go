package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

type openAIClient struct {
	cfg Config
	url string
}

// NewOpenAICompatible returns a client for the Chat Completions API that OpenAI
// and many gateways and local servers implement. cfg.BaseURL (for example
// https://api.openai.com/v1) is required.
func NewOpenAICompatible(cfg Config) (Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("llm: openai_compatible requires a base_url")
	}
	if cfg.APIKey == "" {
		return nil, errors.New("llm: api key is required")
	}
	return &openAIClient{cfg: cfg, url: base + "/chat/completions"}, nil
}

type oaiRequest struct {
	Model         string         `json:"model"`
	Messages      []oaiMessage   `json:"messages"`
	Tools         []oaiTool      `json:"tools,omitempty"`
	MaxTokens     int            `json:"max_tokens"`
	Temperature   *float64       `json:"temperature,omitempty"`
	Stream        bool           `json:"stream,omitempty"`
	StreamOptions *oaiStreamOpts `json:"stream_options,omitempty"`
}

type oaiStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    *string       `json:"content,omitempty"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters,omitempty"`
	} `json:"function"`
}

type oaiToolCall struct {
	Index int    `json:"index,omitempty"`
	ID    string `json:"id,omitempty"`
	Type  string `json:"type,omitempty"`
	// ExtraContent carries provider extensions such as Gemini's thought signature.
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
	Function     struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type oaiUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type oaiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

type oaiResponse struct {
	Choices []struct {
		Message struct {
			Content   *string       `json:"content"`
			ToolCalls []oaiToolCall `json:"tool_calls"`
		} `json:"message"`
		Delta struct {
			Content   *string       `json:"content"`
			ToolCalls []oaiToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *oaiUsage `json:"usage"`
	Error *oaiError `json:"error"`
}

func (c *openAIClient) buildRequest(req Request, stream bool) oaiRequest {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	out := oaiRequest{Model: req.Model, MaxTokens: maxTokens, Temperature: req.Temperature}
	if stream {
		out.Stream = true
		out.StreamOptions = &oaiStreamOpts{IncludeUsage: true}
	}
	if req.System != "" {
		out.Messages = append(out.Messages, oaiMessage{Role: "system", Content: new(req.System)})
	}
	for _, m := range req.Messages {
		out.Messages = append(out.Messages, toOAIMessage(m))
	}
	for _, t := range req.Tools {
		var ot oaiTool
		ot.Type = "function"
		ot.Function.Name, ot.Function.Description, ot.Function.Parameters = t.Name, t.Description, t.InputSchema
		out.Tools = append(out.Tools, ot)
	}
	return out
}

func toOAIMessage(m Message) oaiMessage {
	switch m.Role {
	case RoleTool:
		text := m.Text
		if m.IsError {
			text = "ERROR: " + text // Chat Completions has no error flag on tool results
		}
		return oaiMessage{Role: "tool", ToolCallID: m.ToolCallID, Content: &text}
	case RoleAssistant:
		out := oaiMessage{Role: "assistant"}
		if m.Text != "" {
			out.Content = new(m.Text)
		}
		for _, tc := range m.ToolCalls {
			var call oaiToolCall
			call.ID, call.Type, call.ExtraContent = tc.ID, "function", tc.Extra
			call.Function.Name, call.Function.Arguments = tc.Name, string(tc.Arguments)
			out.ToolCalls = append(out.ToolCalls, call)
		}
		return out
	default:
		return oaiMessage{Role: "user", Content: new(m.Text)}
	}
}

func (c *openAIClient) post(ctx context.Context, body oaiRequest) (*http.Response, error) {
	resp, err := postJSON(ctx, c.cfg.httpClient(), c.url, c.cfg.APIKey,
		map[string]string{"Authorization": "Bearer " + c.cfg.APIKey}, body)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *openAIClient) Complete(ctx context.Context, req Request) (*Response, error) {
	res, err := c.post(ctx, c.buildRequest(req, false))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var parsed oaiResponse
	if err := decodeJSON(res.Body, &parsed); err != nil {
		return nil, err
	}
	if parsed.Error != nil {
		return nil, oaiStreamError(parsed.Error, c.cfg.APIKey)
	}
	if len(parsed.Choices) == 0 {
		return nil, &Error{Kind: KindUnavailable, Message: "provider returned no choices"}
	}
	ch := parsed.Choices[0]
	out := &Response{StopReason: oaiStopReason(ch.FinishReason)}
	if ch.Message.Content != nil {
		out.Text = *ch.Message.Content
	}
	for _, tc := range ch.Message.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: toolArgs(tc.Function.Arguments), Extra: tc.ExtraContent})
	}
	if len(out.ToolCalls) > 0 {
		out.StopReason = StopToolUse
	}
	if parsed.Usage != nil {
		out.Usage = Usage{InputTokens: parsed.Usage.PromptTokens, OutputTokens: parsed.Usage.CompletionTokens}
	}
	return out, nil
}

func (c *openAIClient) Stream(ctx context.Context, req Request, onText func(string) error) (*Response, error) {
	res, err := c.post(ctx, c.buildRequest(req, true))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	out := &Response{}
	var text strings.Builder
	calls := map[int]*ToolCall{}
	args := map[int]*strings.Builder{}
	finished := false

	err = readSSE(res.Body, func(_, data string) error {
		if strings.TrimSpace(data) == "[DONE]" {
			finished = true
			return errStreamDone
		}
		var chunk oaiResponse
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return &Error{Kind: KindUnavailable, Message: "malformed stream chunk from provider"}
		}
		if chunk.Error != nil {
			return oaiStreamError(chunk.Error, c.cfg.APIKey)
		}
		if chunk.Usage != nil {
			out.Usage = Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		for _, ch := range chunk.Choices {
			if d := ch.Delta.Content; d != nil && *d != "" {
				text.WriteString(*d)
				if err := onText(*d); err != nil {
					return err
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				call, ok := calls[tc.Index]
				if !ok {
					call = &ToolCall{}
					calls[tc.Index] = call
					args[tc.Index] = &strings.Builder{}
				}
				if tc.ID != "" {
					call.ID = tc.ID
				}
				if tc.Function.Name != "" {
					call.Name = tc.Function.Name
				}
				if len(tc.ExtraContent) > 0 {
					call.Extra = tc.ExtraContent
				}
				args[tc.Index].WriteString(tc.Function.Arguments)
			}
			if ch.FinishReason != "" {
				out.StopReason = oaiStopReason(ch.FinishReason)
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStreamDone) {
		return nil, err
	}
	if !finished && out.StopReason == "" {
		return nil, streamTruncated()
	}
	out.Text = text.String()
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		calls[i].Arguments = toolArgs(args[i].String())
		out.ToolCalls = append(out.ToolCalls, *calls[i])
	}
	if len(out.ToolCalls) > 0 {
		out.StopReason = StopToolUse
	}
	if out.StopReason == "" {
		out.StopReason = StopEndTurn
	}
	return out, nil
}

func oaiStopReason(finish string) StopReason {
	switch finish {
	case "tool_calls", "function_call":
		return StopToolUse
	case "length":
		return StopMaxTokens
	default:
		return StopEndTurn
	}
}

// toolArgs normalizes the arguments string: some providers send "" for a call
// with no parameters.
func toolArgs(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(s)
}

// oaiStreamError classifies an error object delivered inside a 200 response.
func oaiStreamError(e *oaiError, apiKey string) error {
	code := fmt.Sprint(e.Code)
	lower := strings.ToLower(e.Type + " " + code + " " + e.Message)
	status := 0
	kind := KindUnavailable
	switch {
	case strings.Contains(lower, "rate_limit"), strings.Contains(lower, "rate limit"):
		kind, status = KindRateLimit, 429
	case strings.Contains(lower, "invalid_api_key"), strings.Contains(lower, "authentication"):
		kind, status = KindAuth, 401
	default:
		for _, m := range contextExceededMarkers {
			if strings.Contains(lower, m) {
				kind = KindContextExceeded
			}
		}
	}
	return &Error{Kind: kind, Status: status, Message: sanitizeMessage(e.Message, apiKey)}
}
