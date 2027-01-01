package secret_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/secret/v1/secretv1connect"
)

// Every SecretService RPC must reach requirePermission, so an RPC added later
// without an authorisation check fails here (INV-07).
func TestEveryRPCReachesTheAuthorisationGuard(t *testing.T) {
	handler := reflect.TypeOf((*secretv1connect.SecretServiceHandler)(nil)).Elem()

	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission", "requirePermissionAs"}, nil)

	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
