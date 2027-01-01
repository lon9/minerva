// Package mcpclient is the AI service's access to the MCP tools. It runs the
// same tool definitions as mcp-adapter inside this process, rather than calling
// the adapter, so that the adapter (which publishes AI tools) and the AI service
// do not call each other. It only exposes tools on a per-feature allowlist, and
// implements agent.ToolRunner.
package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lon9/minerva/pkg/llm"
)

var (
	// ErrInvalidConfig means Config is missing a required field.
	ErrInvalidConfig = errors.New("mcpclient: invalid config")
	// ErrToolNotAllowed means a tool outside the allowlist was requested.
	ErrToolNotAllowed = errors.New("mcpclient: tool not allowed")
	// ErrToolUnavailable means an allowlisted tool is not published by the adapter.
	ErrToolUnavailable = errors.New("mcpclient: allowlisted tool unavailable")
	// ErrToolNotReadOnly means an allowlisted tool is not annotated read-only.
	ErrToolNotReadOnly = errors.New("mcpclient: allowlisted tool is not read-only")
)

// Config describes one connection, which lives for one run.
type Config struct {
	// Server has the tools registered, bound to the end user's credentials
	// (on-behalf-of, ai-service-design S2).
	Server *mcp.Server
	// Allow lists the tool names the feature may use, in the order offered.
	Allow []string
	// Release, if set, frees what Server calls through. It runs on Close, and
	// when Connect fails.
	Release func() error
}

// Client is a connected, allowlisted view of the adapter's tools.
type Client struct {
	session *mcp.ClientSession
	tools   []llm.ToolDefinition
	allowed map[string]struct{}
	release func() error
}

// Connect opens a session and resolves the allowlist against the server's
// tools. It fails closed: an allowlisted tool that is missing, or not annotated
// read-only, aborts the connection rather than being silently dropped.
func Connect(ctx context.Context, cfg Config) (*Client, error) {
	release := cfg.Release
	if release == nil {
		release = func() error { return nil }
	}
	if cfg.Server == nil {
		_ = release()
		return nil, fmt.Errorf("%w: server is required", ErrInvalidConfig)
	}

	clientSide, serverSide := mcp.NewInMemoryTransports()
	if _, err := cfg.Server.Connect(ctx, serverSide, nil); err != nil {
		_ = release()
		return nil, fmt.Errorf("mcpclient: serve: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "minerva-ai", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		_ = release()
		return nil, fmt.Errorf("mcpclient: connect: %w", err)
	}

	c := &Client{session: session, allowed: make(map[string]struct{}, len(cfg.Allow)), release: release}
	if err := c.resolve(ctx, cfg.Allow); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) resolve(ctx context.Context, allow []string) error {
	published := map[string]*mcp.Tool{}
	for tool, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("mcpclient: list tools: %w", err)
		}
		published[tool.Name] = tool
	}
	for _, name := range allow {
		tool, ok := published[name]
		if !ok {
			return fmt.Errorf("%w: %s", ErrToolUnavailable, name)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			return fmt.Errorf("%w: %s", ErrToolNotReadOnly, name)
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return fmt.Errorf("mcpclient: tool %s schema: %w", name, err)
		}
		c.allowed[name] = struct{}{}
		c.tools = append(c.tools, llm.ToolDefinition{Name: name, Description: tool.Description, InputSchema: schema})
	}
	return nil
}

// Tools returns the definitions to offer the model.
func (c *Client) Tools() []llm.ToolDefinition {
	return append([]llm.ToolDefinition(nil), c.tools...)
}

// Run calls an allowlisted tool and returns its text content. A tool-reported
// error is returned as an error carrying the tool's text.
func (c *Client) Run(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if _, ok := c.allowed[name]; !ok {
		return "", fmt.Errorf("%w: %s", ErrToolNotAllowed, name)
	}
	var arguments map[string]any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &arguments); err != nil {
			return "", fmt.Errorf("mcpclient: arguments must be a JSON object: %w", err)
		}
	}
	res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		return "", fmt.Errorf("mcpclient: call %s: %w", name, err)
	}
	text := textOf(res.Content)
	if res.IsError {
		return "", errors.New(text)
	}
	return text, nil
}

// Close ends the session.
func (c *Client) Close() error { return errors.Join(c.session.Close(), c.release()) }

func textOf(content []mcp.Content) string {
	var b strings.Builder
	for _, part := range content {
		if t, ok := part.(*mcp.TextContent); ok {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
