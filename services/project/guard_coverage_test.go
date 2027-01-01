package project_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
)

// Every ProjectService RPC must reach requirePermission (INV-07). CreateProject and
// ListProjects are scoped to the calling principal (the Organization check and the
// membership filter live in the service), so they have no Project to authorise against.
func TestEveryTenantRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*projectv1connect.ProjectServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, []string{"CreateProject", "ListProjects"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
