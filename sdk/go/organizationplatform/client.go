// Package organizationplatform wraps the generated
// OrganizationPlatformAdminService gRPC stub (organization-service-design.md
// 3.2章) with a 1:1, UX-free client for the trusted-system-service-only RPC
// surface. Operators reach it through operator.Client; cli-operator owns the
// judgment about how commands present it.
package organizationplatform

import (
	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// Client is operator.Client's OrganizationPlatform field's type.
type Client struct {
	admin organizationv1.OrganizationPlatformAdminServiceClient
}

// NewClient builds an organizationplatform.Client on top of an already-dialed
// connection (operator.Client.Conn(), which has auth/interceptor plumbing
// already wired). The connection must reach OrganizationPlatformAdminService
// through Traefik's internal entryPoint (ForwardAuth-guarded).
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{admin: organizationv1.NewOrganizationPlatformAdminServiceClient(cc)}
}
