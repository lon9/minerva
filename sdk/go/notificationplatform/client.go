// Package notificationplatform wraps the generated
// NotificationPlatformAdminService gRPC stub (notification-service-design.md
// 7 章) with a 1:1, UX-free client for Operators, mirroring
// sdk/go/routingplatform. Every RPC is Operator-or-trusted-system-service
// gated server side; the minerva-operator CLI (cli-operator) is the only place
// the confirmation and output judgment belongs.
package notificationplatform

import (
	"google.golang.org/grpc"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// Client is operator.Client's NotificationPlatform field's type.
type Client struct {
	admin notificationv1.NotificationPlatformAdminServiceClient
}

// NewClient builds a notificationplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired). The connection must reach NotificationPlatformAdminService
// through Traefik's internal entryPoint (ForwardAuth-guarded), the same
// constraint as routingplatform.NewClient.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: notificationv1.NewNotificationPlatformAdminServiceClient(cc)}
}
