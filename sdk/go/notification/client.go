// Package notification wraps the generated NotificationService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List*/Watch* iteration hidden behind sdk/go/internal/paging (List)
// and a hand-rolled streaming iterator (Watch). The minerva CLI
// (cli/pkg/notification) is the only place that layer of judgment belongs.
// It never talks to NotificationIngestService (internal-only, no CLI/SDK
// surface, notification-service-design.md 3 章) or
// NotificationPlatformAdminService (Operator or trusted system service, exposed via cli-operator
// instead).
package notification

import (
	"google.golang.org/grpc"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// Client is the design doc 8 章 paas.Client.Notification field's type.
type Client struct {
	svc notificationv1.NotificationServiceClient
}

// NewClient builds a notification.Client on top of an already-dialed
// connection (paas.Client.Conn(), which has auth/interceptor plumbing
// already wired - design doc 3-4 章). Callers never construct the generated
// stub client themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: notificationv1.NewNotificationServiceClient(cc)}
}
