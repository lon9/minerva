package mcpadapter

import (
	"testing"

	// Importing the generated Notification package for its side effects is
	// what makes NotificationService's annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035).
	_ "github.com/lon9/minerva/proto/paas/notification/v1"
)

// TestRegisterAll_exposesNotificationTenantTools guards the tenant
// NotificationService unary RPCs. They are read-only or mark-as-read operations
// on the caller's own notifications, and WatchNotifications is a server stream
// that is deliberately not an MCP tool.
func TestRegisterAll_exposesNotificationTenantTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"notification_list_notifications",
		"notification_get_unread_count",
		"notification_mark_as_read",
		"notification_mark_all_as_read",
	} {
		if _, ok := tools[name]; !ok {
			t.Errorf("tool %q not registered for AudienceTenant", name)
		}
	}
	assertReadOnlyTool(t, tools, "notification_list_notifications")
	assertReadOnlyTool(t, tools, "notification_get_unread_count")
	if _, ok := tools["notification_watch_notifications"]; ok {
		t.Errorf("streaming RPC notification_watch_notifications must not be registered as an MCP tool")
	}
}
