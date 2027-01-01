package application_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// Every ApplicationPlatformAdminService RPC must reach an Operator / trusted-system-service guard (INV-07).
func TestEveryApplicationPlatformAdminServiceRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*applicationv1connect.ApplicationPlatformAdminServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "PlatformAdminServer", handler, []string{"RequireOperator", "RequireOperatorFromHeaders", "RequireTrustedSystemService", "RequireOperatorOrTrustedSystemService", "RequireOperatorOrTrustedSystemServiceFromHeaders", "RequireOperatorOrTrustedSystemServiceFromContext", "RequireOperatorFromContext", "requireOperatorOrTrusted", "requireOperator", "requireTrustedSystemService", "requireOperatorOrTrustedSystemService", "requireDeletionTaskOperator", "requireDeletionStatusOperator"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("platform RPCs without a caller guard: %v", unguarded)
	}
}

// Every ApplicationPlatformService RPC must reach an Operator / trusted-system-service guard (INV-07).
func TestEveryApplicationPlatformServiceRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*applicationv1connect.ApplicationPlatformServiceHandler)(nil)).Elem()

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
