// Package routing wraps the generated RoutingService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/domain) is the only place that layer of judgment belongs.
package routing

import (
	"google.golang.org/grpc"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

// Client is the design doc 8 章 paas.Client.Routing field's type.
type Client struct {
	svc routingv1.RoutingServiceClient
}

// NewClient builds a routing.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: routingv1.NewRoutingServiceClient(cc)}
}
