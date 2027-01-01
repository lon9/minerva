package metering_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
)

// Every MeteringService RPC must reach requirePermission (INV-07).
func TestEveryTenantRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*meteringv1connect.MeteringServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
