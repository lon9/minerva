package notification_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/notification"
)

func TestPermissionSpecs_IncludesNotificationsReceiveKeyAtReaderTier(t *testing.T) {
	// Arrange: notification-service-design.md 4.2節's standard registration
	// path for a source service's own "<service>.notifications.receive" key
	// (mirrors services/project's PermissionProjectNotificationsReceive) -
	// Notification Service is now itself a source (Operator-authored
	// SendNotification events), so it must register this key at tier=reader
	// so it lands in every basic role automatically.
	want := rbac.PermissionSpec{Key: notification.PermissionNotificationsReceive, Tier: rbac.TierReader}

	// Act & Assert
	for _, spec := range notification.PermissionSpecs {
		if spec.Key == want.Key {
			if spec != want {
				t.Fatalf("PermissionSpecs entry for %q = %+v, want %+v", want.Key, spec, want)
			}
			return
		}
	}
	t.Fatalf("PermissionSpecs is missing %q", want.Key)
}

func TestPermissionNotificationsReceive_HasTheServiceQualifiedKeyName(t *testing.T) {
	// Arrange: notification-worker's fanout.go derives the permission key as
	// "<sourceService>.notifications.receive" - for Operator-authored events
	// sourceService is "notification" (cmd/notification-admin's
	// platformevents.SenderConfig.SourceService), so the key registered here
	// must match exactly or PROJECT-scope fan-out would check a key nobody
	// was ever granted.
	want := "notification.notifications.receive"

	// Act
	got := notification.PermissionNotificationsReceive

	// Assert
	if got != want {
		t.Fatalf("PermissionNotificationsReceive = %q, want %q", got, want)
	}
}
