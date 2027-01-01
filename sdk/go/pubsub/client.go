// Package pubsub wraps the generated PubSubService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/pubsub) is the only place that layer of judgment belongs.
package pubsub

import (
	"google.golang.org/grpc"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// Client is the design doc 8 章 paas.Client.PubSub field's type.
type Client struct {
	svc pubsubv1.PubSubServiceClient
}

// NewClient builds a pubsub.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: pubsubv1.NewPubSubServiceClient(cc)}
}
