package metering_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
)

// Every MeteringPlatformAdminService RPC must reach an Operator / trusted-system-service guard (INV-07).
func TestEveryMeteringPlatformAdminServiceRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*meteringv1connect.MeteringPlatformAdminServiceHandler)(nil)).Elem()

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
