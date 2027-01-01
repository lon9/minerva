package notification_test

import (
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
)

// Every destination RPC on the tenant NotificationService must reach
// requireDestinationPermission (INV-07). The recipient-scoped notification RPCs
// act only on the caller's own notifications and are exempt.
func TestEveryTenantDestinationRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*notificationv1connect.NotificationServiceHandler)(nil)).Elem()
	recipientScoped := []string{"ListNotifications", "WatchNotifications", "MarkAsRead", "MarkAllAsRead", "GetUnreadCount"}

	// Act
	unguarded, err := guardcheck.Unguarded(".", "QueryServer", handler, []string{"requireDestinationPermission"}, recipientScoped)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("RPCs without an authorisation guard: %v", unguarded)
	}
}

// Every NotificationPlatformAdminService RPC must reach an Operator guard.
func TestEveryPlatformRPCReachesAnOperatorGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*notificationv1connect.NotificationPlatformAdminServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "PlatformServer", handler, []string{"platformDestinations", "requireOperatorOrTrustedSystemService"}, nil)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(unguarded) > 0 {
		t.Fatalf("platform RPCs without an operator guard: %v", unguarded)
	}
}
