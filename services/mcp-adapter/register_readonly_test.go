package mcpadapter

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// An MCP token without mcp:write is offered only the tools it can call.
func TestRegisterAll_readOnlyListsOnlyReadTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	if err := RegisterAll(server, stubConn{}, protomcp.AudienceTenant, protomcp.ReadOnlyTools()); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	result, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	names := map[string]bool{}
	for _, tool := range result.Tools {
		names[tool.Name] = true
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q is not read-only", tool.Name)
		}
	}
	for _, want := range []string{"project_get_project", "wait_for_resource"} {
		if !names[want] {
			t.Errorf("read tool %q is missing", want)
		}
	}
	for _, unwanted := range []string{"project_create_environment", "storage_get_storage_credentials", "ai_analyze_failure"} {
		if names[unwanted] {
			t.Errorf("tool %q needs mcp:write and must not be offered", unwanted)
		}
	}
}
