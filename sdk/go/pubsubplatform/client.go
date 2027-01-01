// Package pubsubplatform wraps the generated PubSubPlatformAdminService gRPC
// stub (pubsub-service-design.md 6 章) with a 1:1, UX-free client for
// Operators and trusted system services, mirroring sdk/go/routingplatform.
// ListAllAccounts is Operator-callable; SuspendAccount and ResumeAccount succeed
// only for a credential that belongs to a registered trusted system service.
package pubsubplatform

import (
	"google.golang.org/grpc"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// Client is operator.Client's PubSubPlatform field's type.
type Client struct {
	admin pubsubv1.PubSubPlatformAdminServiceClient
}

// NewClient builds a pubsubplatform.Client on top of an already-dialed
// connection (operator.Client.Conn()). The connection must reach
// PubSubPlatformAdminService through Traefik's internal entryPoint
// (ForwardAuth-guarded), the same constraint as routingplatform.NewClient.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: pubsubv1.NewPubSubPlatformAdminServiceClient(cc)}
}
