// Package databaseplatform wraps the generated DatabasePlatformAdminService
// gRPC stub (database-service-design.md 5.1) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting - mirrors sdk/go/routingplatform's
// shape, for Database Service's Operator-facing RPC surface. cli-operator is
// the only place that layer of judgment belongs.
package databaseplatform

import (
	"google.golang.org/grpc"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// Client is operator.Client's DatabasePlatform field's type.
type Client struct {
	admin databasev1.DatabasePlatformAdminServiceClient
}

// NewClient builds a databaseplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired).
//
// The connection must reach DatabasePlatformAdminService through Traefik's
// internal entryPoint (ForwardAuth-guarded). Dialing database-admin's internal
// listener directly bypasses the ForwardAuth middleware that sets the
// trusted-caller headers the is_operator guard depends on, so the RPCs will be
// rejected as unable to identify their caller.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: databasev1.NewDatabasePlatformAdminServiceClient(cc)}
}
