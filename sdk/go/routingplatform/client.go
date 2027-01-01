// Package routingplatform wraps the generated RoutingPlatformAdminService gRPC
// stub (routing-service-design.md 6 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods -
// mirrors sdk/go/applicationplatform's shape, for the Routing Service's
// Operator-facing abuse-handling RPC surface. cli-operator is the only place
// that layer of judgment belongs.
package routingplatform

import (
	"google.golang.org/grpc"

	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

// Client is operator.Client's RoutingPlatform field's type.
type Client struct {
	admin routingv1.RoutingPlatformAdminServiceClient
}

// NewClient builds a routingplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired).
//
// The connection must reach RoutingPlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded, deploy/helm/traefik/dynamic/routing-platform-routers.yml)
// - dialing routing-admin's internal listener directly bypasses the
// ForwardAuth middleware that sets the trusted-system-service claim headers
// the guard depends on, and the RPCs will be rejected as unable to identify
// their caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: routingv1.NewRoutingPlatformAdminServiceClient(cc)}
}
