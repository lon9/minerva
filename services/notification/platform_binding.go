package notification

import (
	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
)

// PlatformBindingPolicy binds each NotificationPlatformAdminService RPC to
// the trusted services that call it (ADR-0125, IMP-05). No product service
// calls them; they are for platform automation.
func PlatformBindingPolicy() caller.ServiceBindingPolicy {
	return caller.ServiceBindingPolicy{
		Trusted: map[string][]string{
			notificationv1connect.NotificationPlatformAdminServiceListNotificationsProcedure:  {caller.PlatformAutomation},
			notificationv1connect.NotificationPlatformAdminServiceWatchNotificationsProcedure: {caller.PlatformAutomation},
			notificationv1connect.NotificationPlatformAdminServiceMarkAsReadProcedure:         {caller.PlatformAutomation},
			notificationv1connect.NotificationPlatformAdminServiceSendNotificationProcedure:   {caller.PlatformAutomation},
		},
		// PLATFORM destinations hold a webhook secret and decide where
		// Operator-scope notifications leave the platform: a human Operator only
		// (ADR-0135 Decision 3), never a trusted service.
		OperatorOnly: []string{
			notificationv1connect.NotificationPlatformAdminServiceCreateDestinationProcedure,
			notificationv1connect.NotificationPlatformAdminServiceListDestinationsProcedure,
			notificationv1connect.NotificationPlatformAdminServiceGetDestinationProcedure,
			notificationv1connect.NotificationPlatformAdminServiceUpdateDestinationProcedure,
			notificationv1connect.NotificationPlatformAdminServiceDeleteDestinationProcedure,
			notificationv1connect.NotificationPlatformAdminServiceTestDestinationProcedure,
		},
	}
}

// BindingInterceptor is the server interceptor that restricts the callers of this service's platform RPCs; it is passed to connect.NewServer.
func BindingInterceptor() connect.ServerInterceptor {
	return caller.ServiceBindingInterceptor(PlatformBindingPolicy())
}
