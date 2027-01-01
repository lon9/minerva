package manifest_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
)

// Every ManifestService RPC must reach requirePermission (INV-07).
func TestEveryRPCReachesTheAuthorisationGuard(t *testing.T) {
	handler := reflect.TypeOf((*manifestv1connect.ManifestServiceHandler)(nil)).Elem()

	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
