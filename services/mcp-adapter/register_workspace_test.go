package mcpadapter

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"

	_ "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// Deleting loses the files, so it asks first. Running a command and moving files do not: a person
// is often absent, and the effect stays inside the workspace. None of them is read-only, so they
// need the change scope (ADR-0161).
func TestRegisterAll_exposesWorkspaceTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{"workspace_get_workspace", "workspace_list_workspaces", "workspace_list_workspace_images"} {
		assertReadOnlyTool(t, tools, name)
	}
	assertDestructiveTool(t, tools, "workspace_delete_workspace")
	for _, name := range []string{"workspace_create_workspace", "workspace_exec_command", "workspace_write_file", "workspace_read_file"} {
		assertWriteTool(t, tools, name)
	}
}

// deadlineConn records how long each call had until its deadline.
type deadlineConn struct {
	stubConn
	left map[string]time.Duration
}

func (c deadlineConn) Invoke(ctx context.Context, method string, _, _ any, _ ...grpc.CallOption) error {
	if d, ok := ctx.Deadline(); ok {
		c.left[method] = time.Until(d)
	}
	return nil
}

// The connection gives a call 30 s; a command may run for 45 s.
func TestRegisterAll_WorkspaceCallsOutliveTheCommandLimit(t *testing.T) {
	conn := deadlineConn{left: map[string]time.Duration{}}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	if err := RegisterAll(server, conn, protomcp.AudienceTenant); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	for tool, method := range map[string]string{
		"workspace_exec_command": "ExecCommand", "workspace_write_file": "WriteFile", "workspace_read_file": "ReadFile",
	} {
		args := map[string]any{"project_id": "p", "environment_id": "e", "workspace_id": "w", "path": "f"}
		if method == "ExecCommand" {
			delete(args, "path")
			args["command"] = []string{"true"}
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", tool, err, res)
		}
		left := conn.left["/paas.workspace.v1.WorkspaceService/"+method]
		if left < 55*time.Second || left > 60*time.Second {
			t.Errorf("%s: deadline in %s, want 60s", tool, left)
		}
	}
}
