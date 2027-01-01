package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type echoIn struct {
	Name string `json:"name"`
}

// fakeAdapter is an MCP server standing in for the registered tools. It records
// which tools were invoked.
type fakeAdapter struct {
	server *mcp.Server

	mu      sync.Mutex
	invoked []string
}

func newFakeAdapter(t *testing.T) *fakeAdapter {
	t.Helper()
	f := &fakeAdapter{}
	server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "0"}, nil)

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	add := func(name string, ann *mcp.ToolAnnotations, h func(in echoIn) (*mcp.CallToolResult, error)) {
		mcp.AddTool(server, &mcp.Tool{Name: name, Description: name + " tool", Annotations: ann},
			func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
				f.mu.Lock()
				f.invoked = append(f.invoked, name)
				f.mu.Unlock()
				res, err := h(in)
				return res, nil, err
			})
	}
	text := func(s string) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
	}
	add("GetBuild", readOnly, func(in echoIn) (*mcp.CallToolResult, error) { return text("build " + in.Name), nil })
	add("GetRelease", readOnly, func(in echoIn) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "release not found"}}}, nil
	})
	add("DeleteApplication", &mcp.ToolAnnotations{}, func(echoIn) (*mcp.CallToolResult, error) { return text("deleted"), nil })
	add("ListApplications", readOnly, func(echoIn) (*mcp.CallToolResult, error) { return text("apps"), nil })

	f.server = server
	return f
}

func (f *fakeAdapter) invokedTools() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.invoked...)
}

func connect(t *testing.T, f *fakeAdapter, allow ...string) *Client {
	t.Helper()
	c, err := Connect(context.Background(), Config{Server: f.server, Allow: allow})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestClose_releasesWhatTheServerCallsThrough(t *testing.T) {
	released := 0
	release := func() error { released++; return nil }
	f := newFakeAdapter(t)

	c, err := Connect(context.Background(), Config{Server: f.server, Allow: []string{"GetBuild"}, Release: release})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = c.Close()
	_, err = Connect(context.Background(), Config{Server: newFakeAdapter(t).server, Allow: []string{"NoSuchTool"}, Release: release})

	if !errors.Is(err, ErrToolUnavailable) || released != 2 {
		t.Fatalf("err = %v, released %d times, want 2 (close and failed connect)", err, released)
	}
}

func TestTools_offersOnlyAllowlistedTools(t *testing.T) {
	f := newFakeAdapter(t)
	c := connect(t, f, "GetBuild", "GetRelease")

	var names []string
	for _, d := range c.Tools() {
		names = append(names, d.Name)
		if len(d.InputSchema) == 0 || !json.Valid(d.InputSchema) {
			t.Errorf("tool %s has invalid input schema %q", d.Name, d.InputSchema)
		}
	}
	if strings.Join(names, ",") != "GetBuild,GetRelease" {
		t.Fatalf("tools = %v, want only the allowlist in allowlist order", names)
	}
}

func TestRun_refusesToolOutsideAllowlistWithoutCallingAdapter(t *testing.T) {
	f := newFakeAdapter(t)
	c := connect(t, f, "GetBuild")

	_, err := c.Run(context.Background(), "ListApplications", json.RawMessage(`{}`))

	if !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("err = %v, want ErrToolNotAllowed", err)
	}
	if got := f.invokedTools(); len(got) != 0 {
		t.Fatalf("adapter invoked %v, want nothing", got)
	}
}

func TestConnect_rejectsAllowlistedToolThatIsNotReadOnly(t *testing.T) {
	f := newFakeAdapter(t)

	_, err := Connect(context.Background(), Config{Server: f.server, Allow: []string{"GetBuild", "DeleteApplication"}})

	if !errors.Is(err, ErrToolNotReadOnly) {
		t.Fatalf("err = %v, want ErrToolNotReadOnly", err)
	}
}

func TestConnect_rejectsAllowlistedToolMissingFromAdapter(t *testing.T) {
	f := newFakeAdapter(t)

	_, err := Connect(context.Background(), Config{Server: f.server, Allow: []string{"NoSuchTool"}})

	if !errors.Is(err, ErrToolUnavailable) {
		t.Fatalf("err = %v, want ErrToolUnavailable", err)
	}
}

func TestConnect_requiresAServer(t *testing.T) {
	if _, err := Connect(context.Background(), Config{Allow: []string{"GetBuild"}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("err = %v, want ErrInvalidConfig", err)
	}
}

func TestRun_returnsTextContentOfSuccessfulCall(t *testing.T) {
	f := newFakeAdapter(t)
	c := connect(t, f, "GetBuild")

	out, err := c.Run(context.Background(), "GetBuild", json.RawMessage(`{"name":"b1"}`))

	if err != nil || out != "build b1" {
		t.Fatalf("out=%q err=%v, want %q", out, err, "build b1")
	}
}

func TestRun_surfacesToolErrorAsError(t *testing.T) {
	f := newFakeAdapter(t)
	c := connect(t, f, "GetRelease")

	_, err := c.Run(context.Background(), "GetRelease", json.RawMessage(`{"name":"r1"}`))

	if err == nil || !strings.Contains(err.Error(), "release not found") {
		t.Fatalf("err = %v, want the tool's error text", err)
	}
}

func TestRun_rejectsMalformedArguments(t *testing.T) {
	f := newFakeAdapter(t)
	c := connect(t, f, "GetBuild")

	if _, err := c.Run(context.Background(), "GetBuild", json.RawMessage(`[1,2]`)); err == nil {
		t.Fatal("want error for non-object arguments")
	}
	if got := f.invokedTools(); len(got) != 0 {
		t.Fatalf("adapter invoked %v, want nothing", got)
	}
}
