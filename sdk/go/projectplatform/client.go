// Package projectplatform wraps the generated ProjectPlatformAdminService
// gRPC stub (ADR-0057) with a 1:1, UX-free client: no confirmation prompts,
// no output formatting, just proto-faithful methods - mirrors
// sdk/go/platformadmin's shape exactly, just for Project Service's
// Operator-facing RPC surface instead of IAM's. cli-operator is the only
// place that layer of judgment belongs.
package projectplatform

import (
	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// Client is the docs/design/operator-cli-sdk-design.md 8 章 operator.Client's
// ProjectPlatform field's type.
type Client struct {
	admin projectv1.ProjectPlatformAdminServiceClient
}

// NewClient builds a projectplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired). Callers never construct the generated stub client
// themselves.
//
// The connection must reach ProjectPlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded, ADR-0057) - dialing
// project-admin's internal listener directly bypasses the ForwardAuth
// middleware that sets the X-Minerva-Principal-* headers RequireOperator
// depends on, and the RPC below will be rejected as unable to identify its
// caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: projectv1.NewProjectPlatformAdminServiceClient(cc)}
}
