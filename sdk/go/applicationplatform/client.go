// Package applicationplatform wraps the generated
// ApplicationPlatformAdminService gRPC stub (ADR-0082 Decision 4) with a 1:1,
// UX-free client: no output formatting, just proto-faithful methods - mirrors
// sdk/go/projectplatform's shape, for Application Service's Operator-facing
// RPC surface. cli-operator is the only place that layer of judgment belongs.
package applicationplatform

import (
	"google.golang.org/grpc"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// Client is operator.Client's ApplicationPlatform field's type.
type Client struct {
	admin applicationv1.ApplicationPlatformAdminServiceClient
}

// NewClient builds an applicationplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired).
//
// The connection must reach ApplicationPlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded, deploy/helm/traefik/dynamic/application-platform-routers.yml)
// - dialing application-admin's internal listener directly bypasses the
// ForwardAuth middleware that sets the X-Minerva-Principal-* headers the
// Operator guard depends on, and the RPC will be rejected as unable to
// identify its caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: applicationv1.NewApplicationPlatformAdminServiceClient(cc)}
}
