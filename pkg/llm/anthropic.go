package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
)

const (
	defaultAnthropicBaseURL = "https://api.anthropic.com"
	anthropicVersion        = "2023-06-01"
)

type anthropicClient struct {
	cfg Config
	url string
}

// NewAnthropic returns a client for the Anthropic Messages API. cfg.BaseURL
// defaults to https://api.anthropic.com.
func NewAnthropic(cfg Config) (Client, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("llm: api key is required")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultAnthropicBaseURL
	}
	return &anthropicClient{cfg: cfg, url: base + "/v1/messages"}, nil
}

type anRequest struct {
	Model       string      `json:"model"`
	System      string      `json:"system,omitempty"`
	Messages    []anMessage `json:"messages"`
	Tools       []anTool    `json:"tools,omitempty"`
	MaxTokens   int         `json:"max_tokens"`
	Temperature *float64    `json:"temperature,omitempty"`
	Stream      bool        `json:"stream,omitempty"`
}

type anMessage struct {
	Role    string    `json:"role"`
	Content []anBlock `json:"content"`
}

type anBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type anTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type anError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type anResponse struct {
	Content    []anBlock `json:"content"`
	StopReason string    `json:"stop_reason"`
	Usage      anUsage   `json:"usage"`
}

func (c *anthropicClient) buildRequest(req Request, stream bool) anRequest {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}
	out := anRequest{Model: req.Model, System: req.System, MaxTokens: maxTokens, Temperature: req.Temperature, Stream: stream}
	for _, m := range req.Messages {
		out.Messages = appendAnthropicMessage(out.Messages, m)
	}
	for _, t := range req.Tools {
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		out.Tools = append(out.Tools, anTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	return out
}

// appendAnthropicMessage adds m. Tool results are blocks of a user turn, and
// results answering one assistant turn must share that turn, so consecutive
// RoleTool messages merge.
func appendAnthropicMessage(msgs []anMessage, m Message) []anMessage {
	switch m.Role {
	case RoleTool:
		block := anBlock{Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Text, IsError: m.IsError}
		if n := len(msgs); n > 0 && isToolResultTurn(msgs[n-1]) {
			msgs[n-1].Content = append(msgs[n-1].Content, block)
			return msgs
		}
		return append(msgs, anMessage{Role: "user", Content: []anBlock{block}})
	case RoleAssistant:
		var blocks []anBlock
		if m.Text != "" {
			blocks = append(blocks, anBlock{Type: "text", Text: m.Text})
		}
		for _, tc := range m.ToolCalls {
			input := tc.Arguments
			if len(input) == 0 {
				input = json.RawMessage(`{}`)
			}
			blocks = append(blocks, anBlock{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: input})
		}
		return append(msgs, anMessage{Role: "assistant", Content: blocks})
	default:
		return append(msgs, anMessage{Role: "user", Content: []anBlock{{Type: "text", Text: m.Text}}})
	}
}

func isToolResultTurn(m anMessage) bool {
	return m.Role == "user" && len(m.Content) > 0 && m.Content[0].Type == "tool_result"
}

func (c *anthropicClient) post(ctx context.Context, body anRequest) (*http.Response, error) {
	return postJSON(ctx, c.cfg.httpClient(), c.url, c.cfg.APIKey,
		map[string]string{"x-api-key": c.cfg.APIKey, "anthropic-version": anthropicVersion}, body)
}

func (c *anthropicClient) Complete(ctx context.Context, req Request) (*Response, error) {
	res, err := c.post(ctx, c.buildRequest(req, false))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var parsed anResponse
	if err := decodeJSON(res.Body, &parsed); err != nil {
		return nil, err
	}
	out := &Response{
		StopReason: anthropicStopReason(parsed.StopReason),
		Usage:      Usage{InputTokens: parsed.Usage.InputTokens, OutputTokens: parsed.Usage.OutputTokens},
	}
	var text strings.Builder
	for _, b := range parsed.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			out.ToolCalls = append(out.ToolCalls, ToolCall{ID: b.ID, Name: b.Name, Arguments: toolArgs(string(b.Input))})
		}
	}
	out.Text = text.String()
	if len(out.ToolCalls) > 0 {
		out.StopReason = StopToolUse
	}
	return out, nil
}

type anStreamEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage anUsage `json:"usage"`
	} `json:"message"`
	ContentBlock *anBlock `json:"content_block"`
	Delta        struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *anUsage `json:"usage"`
	Error *anError `json:"error"`
}

type anToolState struct {
	call ToolCall
	args strings.Builder
}

func (c *anthropicClient) Stream(ctx context.Context, req Request, onText func(string) error) (*Response, error) {
	res, err := c.post(ctx, c.buildRequest(req, true))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	out := &Response{}
	var text strings.Builder
	tools := map[int]*anToolState{}
	stopped := false

	err = readSSE(res.Body, func(_, data string) error {
		var ev anStreamEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return &Error{Kind: KindUnavailable, Message: "malformed stream event from provider"}
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				out.Usage.InputTokens = ev.Message.Usage.InputTokens
			}
		case "content_block_start":
			if ev.ContentBlock != nil && ev.ContentBlock.Type == "tool_use" {
				tools[ev.Index] = &anToolState{call: ToolCall{ID: ev.ContentBlock.ID, Name: ev.ContentBlock.Name}}
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				text.WriteString(ev.Delta.Text)
				return onText(ev.Delta.Text)
			case "input_json_delta":
				if st, ok := tools[ev.Index]; ok {
					st.args.WriteString(ev.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				out.StopReason = anthropicStopReason(ev.Delta.StopReason)
			}
			if ev.Usage != nil {
				out.Usage.OutputTokens = ev.Usage.OutputTokens
			}
		case "message_stop":
			stopped = true
			return errStreamDone
		case "error":
			return anthropicStreamError(ev.Error, c.cfg.APIKey)
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStreamDone) {
		return nil, err
	}
	if !stopped {
		return nil, streamTruncated()
	}
	out.Text = text.String()
	idx := make([]int, 0, len(tools))
	for i := range tools {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		st := tools[i]
		st.call.Arguments = toolArgs(st.args.String())
		out.ToolCalls = append(out.ToolCalls, st.call)
	}
	if len(out.ToolCalls) > 0 {
		out.StopReason = StopToolUse
	}
	if out.StopReason == "" {
		out.StopReason = StopEndTurn
	}
	return out, nil
}

func anthropicStopReason(r string) StopReason {
	switch r {
	case "tool_use":
		return StopToolUse
	case "max_tokens":
		return StopMaxTokens
	default:
		return StopEndTurn
	}
}

// anthropicStreamError classifies an error event delivered inside a 200 stream.
func anthropicStreamError(e *anError, apiKey string) error {
	if e == nil {
		return &Error{Kind: KindUnavailable, Message: "provider reported an error"}
	}
	kind, status := KindUnavailable, 0
	switch e.Type {
	case "rate_limit_error":
		kind, status = KindRateLimit, 429
	case "authentication_error", "permission_error":
		kind, status = KindAuth, 401
	case "invalid_request_error":
		kind = classifyStatus(400, strings.ToLower(e.Message))
		status = 400
	}
	return &Error{Kind: kind, Status: status, Message: sanitizeMessage(e.Message, apiKey)}
}
