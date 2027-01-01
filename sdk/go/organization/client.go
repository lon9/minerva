// Package organization wraps the generated OrganizationService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/organization) is the only place that layer of judgment belongs.
// It never talks to OrganizationPlatformAdminService (internal-only, no
// CLI/SDK surface, organization-service-design.md 3 章's Phase 3 RPCs).
package organization

import (
	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// Client is the design doc 8 章 paas.Client.Organization field's type.
type Client struct {
	svc organizationv1.OrganizationServiceClient
}

// NewClient builds an organization.Client on top of an already-dialed
// connection (paas.Client.Conn(), which has auth/interceptor plumbing
// already wired - design doc 3-4 章). Callers never construct the generated
// stub client themselves.
func NewClient(cc grpc.ClientConnInterface) *Client {
	return &Client{svc: organizationv1.NewOrganizationServiceClient(cc)}
}
