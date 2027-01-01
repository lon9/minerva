// Package platformadmin wraps the generated IamPlatformAdminService gRPC
// stub (docs/design/operator-cli-sdk-design.md 8 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* pagination hidden behind sdk/go/internal/paging iterators -
// mirrors sdk/go/iam's shape exactly, just for the Operator-facing RPC
// surface (ADR-0022) instead of the tenant-facing one. cli-operator is the
// only place that layer of judgment belongs.
package platformadmin

import (
	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// Client is the docs/design/operator-cli-sdk-design.md 8 章 operator.Client.PlatformAdmin
// field's type.
type Client struct {
	admin iamv1.IamPlatformAdminServiceClient
}

// NewClient builds a platformadmin.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired). Callers never construct the generated stub client
// themselves.
//
// The connection must reach IamPlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded, ADR-0022) - dialing IAM Admin's
// platform-admin port directly bypasses the ForwardAuth middleware that
// sets the X-Minerva-Principal-* headers requireOperator depends on, and
// every RPC below will be rejected as unable to identify its caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: iamv1.NewIamPlatformAdminServiceClient(cc)}
}
