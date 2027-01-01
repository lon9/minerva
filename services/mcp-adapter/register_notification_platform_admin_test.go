package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated Notification package for its side effects is
	// what makes NotificationPlatformAdminService's annotated RPCs discoverable
	// by protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035), the same
	// way register_application_platform_admin_test.go confirms its service.
	_ "github.com/lon9/minerva/proto/paas/notification/v1"
)

// TestRegisterAll_exposesNotificationPlatformAdminToOperatorsOnly guards
// ADR-0036: NotificationPlatformAdminService sits behind the is_operator
// claim alone (no CheckPermission), so its unary RPCs must reach the Operator
// listener only. WatchNotifications is a server stream and is deliberately
// not an MCP tool.
func TestRegisterAll_exposesNotificationPlatformAdminToOperatorsOnly(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	const listName = "notification_platform_admin_list_notifications"
	const markName = "notification_platform_admin_mark_as_read"
	const sendName = "notification_platform_admin_send_notification"

	if _, ok := operatorTools[listName]; !ok {
		t.Errorf("tool %q not registered for AudienceOperator", listName)
	}
	if _, ok := operatorTools[markName]; !ok {
		t.Errorf("tool %q not registered for AudienceOperator", markName)
	}
	if _, ok := operatorTools[sendName]; !ok {
		t.Errorf("tool %q not registered for AudienceOperator", sendName)
	}
	for _, name := range []string{listName, markName, sendName} {
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
	for name := range operatorTools {
		if name == "notification_platform_admin_watch_notifications" {
			t.Errorf("streaming RPC %q must not be registered as an MCP tool", name)
		}
	}
}
