package mcpadapter

import (
	"context"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// listRegisteredTools builds a fresh server, registers every Tenant-audience
// tool via RegisterAll (against stubConn{}, since these tests only check
// what gets registered, not RPC invocation), connects an in-memory client,
// and returns every tool ListTools reports, keyed by name. Existing
// per-service tests (register_iam_test.go, register_project_test.go) all
// assert about Tenant-facing tools, so AudienceTenant is this helper's
// default (ADR-0036); use listRegisteredToolsWithAudience directly for a
// test that needs to see Operator-only tools too.
func listRegisteredTools(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	return listRegisteredToolsWithAudience(t, protomcp.AudienceTenant)
}

func listRegisteredToolsWithAudience(t *testing.T, audience protomcp.Audience) map[string]*mcp.Tool {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test-mcp-adapter", Version: "0.0.1"}, nil)
	if err := RegisterAll(server, stubConn{}, audience); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	// An ElicitationHandler is set (even though these tests never exercise
	// it) so the client declares elicitation capability - otherwise
	// protomcp's hideDestructiveToolsWithoutElicitationMiddleware (design
	// doc 6.4章) would hide every destructive tool from this listing.
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return nil, errors.New("not expected to be called")
		},
	})
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })

	result, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		byName[tool.Name] = tool
	}
	return byName
}

func assertReadOnlyTool(t *testing.T, tools map[string]*mcp.Tool, name string) {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Errorf("tool %q not registered", name)
		return
	}
	if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Errorf("%s.Annotations.ReadOnlyHint = %+v, want true (non-destructive)", name, tool.Annotations)
	}
}

func assertDestructiveTool(t *testing.T, tools map[string]*mcp.Tool, name string) {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Errorf("tool %q not registered", name)
		return
	}
	if tool.Annotations == nil || tool.Annotations.ReadOnlyHint {
		t.Errorf("%s.Annotations.ReadOnlyHint = %+v, want false (destructive)", name, tool.Annotations)
	}
}

// assertWriteTool asserts name is registered as a non-read-only tool (IMP-33).
func assertWriteTool(t *testing.T, tools map[string]*mcp.Tool, name string) {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Errorf("tool %q not registered", name)
		return
	}
	if tool.Annotations == nil || tool.Annotations.ReadOnlyHint {
		t.Errorf("%s.Annotations.ReadOnlyHint = %+v, want false (write)", name, tool.Annotations)
	}
}
