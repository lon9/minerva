// Package functionplatform wraps the generated FunctionPlatformAdminService
// gRPC stub (function-design.md 6章) with a 1:1, UX-free client: no output
// formatting, just proto-faithful methods - mirrors sdk/go/routingplatform's
// shape, for Function Service's Operator-facing RPC surface.
package functionplatform

import (
	"google.golang.org/grpc"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// Client is operator.Client's FunctionPlatform field's type.
type Client struct {
	admin functionv1.FunctionPlatformAdminServiceClient
}

// NewClient builds a functionplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired).
//
// The connection must reach FunctionPlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded). Dialing function-admin's internal
// listener directly bypasses the ForwardAuth middleware that sets the
// trusted-caller headers the is_operator guard depends on, so the RPCs will be
// rejected as unable to identify their caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: functionv1.NewFunctionPlatformAdminServiceClient(cc)}
}
