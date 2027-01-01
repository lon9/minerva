package organization_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
)

// Every OrganizationPlatformAdminService RPC must reach an Operator / trusted-system-service guard (INV-07).
func TestEveryOrganizationPlatformAdminServiceRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*organizationv1connect.OrganizationPlatformAdminServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "PlatformServer", handler, []string{"RequireOperator", "RequireOperatorFromHeaders", "RequireTrustedSystemService", "RequireOperatorOrTrustedSystemService", "RequireOperatorOrTrustedSystemServiceFromHeaders", "RequireOperatorOrTrustedSystemServiceFromContext", "RequireOperatorFromContext", "requireOperatorOrTrusted", "requireOperator", "requireTrustedSystemService", "requireOperatorOrTrustedSystemService", "requireDeletionTaskOperator", "requireDeletionStatusOperator"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("platform RPCs without a caller guard: %v", unguarded)
	}
}
