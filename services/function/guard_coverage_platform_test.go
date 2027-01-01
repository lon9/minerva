package function_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
)

// Every FunctionPlatformAdminService RPC must reach an Operator / trusted-system-service guard (INV-07).
func TestEveryFunctionPlatformAdminServiceRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*functionv1connect.FunctionPlatformAdminServiceHandler)(nil)).Elem()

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

// Every FunctionPlatformService RPC must reach an Operator / trusted-system-service guard (INV-07).
func TestEveryFunctionPlatformServiceRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*functionv1connect.FunctionPlatformServiceHandler)(nil)).Elem()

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
