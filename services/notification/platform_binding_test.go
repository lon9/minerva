package notification_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/caller/bindingtest"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
	"github.com/lon9/minerva/services/notification"
)

// The callers come from the call sites (IMP-05): see PlatformBindingPolicy.
func TestPlatformBindingPolicy(t *testing.T) {
	bindingtest.Verify(t, notification.PlatformBindingPolicy(), caller.Procedures(notificationv1.File_paas_notification_v1_notification_platform_proto.Services().ByName("NotificationPlatformAdminService")), map[string][]string{
		notificationv1connect.NotificationPlatformAdminServiceListNotificationsProcedure:  {caller.PlatformAutomation},
		notificationv1connect.NotificationPlatformAdminServiceWatchNotificationsProcedure: {caller.PlatformAutomation},
		notificationv1connect.NotificationPlatformAdminServiceMarkAsReadProcedure:         {caller.PlatformAutomation},
		notificationv1connect.NotificationPlatformAdminServiceSendNotificationProcedure:   {caller.PlatformAutomation},
	})
}
