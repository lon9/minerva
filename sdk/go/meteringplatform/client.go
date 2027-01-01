// Package meteringplatform wraps the generated MeteringPlatformAdminService
// gRPC stub (ADR-0123, metering-service-design.md 6.2) with a 1:1, UX-free
// client: no output formatting, just proto-faithful methods - mirrors
// sdk/go/routingplatform's shape, for Metering's Operator-facing usage reads.
// cli-operator is the only place that layer of judgment belongs.
package meteringplatform

import (
	"google.golang.org/grpc"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

// Client is operator.Client's MeteringPlatform field's type.
type Client struct {
	admin meteringv1.MeteringPlatformAdminServiceClient
}

// NewClient builds a meteringplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired).
//
// The connection must reach MeteringPlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded). Dialing metering-admin's internal
// listener directly bypasses the ForwardAuth middleware that sets the
// trusted-caller headers the is_operator guard depends on, so the RPCs will be
// rejected as unable to identify their caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: meteringv1.NewMeteringPlatformAdminServiceClient(cc)}
}
