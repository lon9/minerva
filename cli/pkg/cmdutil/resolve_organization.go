package cmdutil

import (
	"context"
	"iter"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/sdk/go/organization"
)

// ResolveOrganization turns an Organization name or id into its id.
func ResolveOrganization(ctx context.Context, c *organization.Client, ref string) (string, error) {
	return ResolveRef("Organization", ref,
		func() iter.Seq2[*organizationv1.Organization, error] { return c.ListOrganizations(ctx) },
		(*organizationv1.Organization).GetOrganizationId, (*organizationv1.Organization).GetName)
}
