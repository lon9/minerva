package workspace_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/workspace/v1/workspacev1connect"
)

// Every WorkspaceServiceHandler RPC must reach requirePermission (INV-07).
func TestEveryRPCReachesTheAuthorisationGuard(t *testing.T) {
	handler := reflect.TypeOf((*workspacev1connect.WorkspaceServiceHandler)(nil)).Elem()

	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
