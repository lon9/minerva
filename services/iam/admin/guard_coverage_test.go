package admin_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
)

// Every IamPlatformAdminService RPC must reach an Operator / trusted-system-service guard (INV-07).
// WhoAmI only reports the caller's own identity.
func TestEveryIamPlatformAdminRPCReachesACallerGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*iamv1connect.IamPlatformAdminServiceHandler)(nil)).Elem()
	guards := []string{"requireOperator", "requireTrustedSystemService", "requireOperatorOrTrustedSystemService"}

	// Act
	unguarded, err := guardcheck.Unguarded(".", "PlatformServer", handler, guards, []string{"WhoAmI"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("platform RPCs without a caller guard: %v", unguarded)
	}
}

// Every IamAdminService RPC must reach requirePermission or one of the
// delegation checks built on it (INV-07). Exempt: GetCurrentUser (the caller's
// own record), ListPermissions (the public permission catalogue) and ListUsers
// (it checks the caller's Organization membership inline). ListMcpClients and
// DeleteMcpClient act only on the caller's own clients.
func TestEveryIamAdminRPCReachesAnAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*iamv1connect.IamAdminServiceHandler)(nil)).Elem()
	guards := []string{"requirePermission"}
	selfScoped := []string{"GetCurrentUser", "ListPermissions", "ListUsers", "ListMcpClients", "DeleteMcpClient"}

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, guards, selfScoped)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}
