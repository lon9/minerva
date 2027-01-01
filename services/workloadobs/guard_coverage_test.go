package workloadobs_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/workloadobs/v1/workloadobsv1connect"
)

// Every WorkloadObservabilityServiceHandler RPC must reach requirePermission, so an RPC added later
// without an authorisation check fails here rather than being open to any
// authenticated caller (INV-07).
func TestEveryRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*workloadobsv1connect.WorkloadObservabilityServiceHandler)(nil)).Elem()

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
