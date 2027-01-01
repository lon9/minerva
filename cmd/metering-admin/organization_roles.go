package main

import (
	"context"
	"fmt"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/metering"
)

// organizationRoles resolves a principal's Organization role through
// OrganizationPlatformAdminService.CheckMembership. A non-member yields "".
type organizationRoles struct {
	client organizationv1.OrganizationPlatformAdminServiceClient
}

var _ metering.OrganizationRoles = organizationRoles{}

func (o organizationRoles) OrganizationRole(ctx context.Context, organizationID, principalID string) (string, error) {
	resp, err := o.client.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{
		OrganizationId: organizationID, PrincipalId: principalID,
	})
	if err != nil {
		return "", fmt.Errorf("check organization membership: %w", err)
	}
	if !resp.GetIsMember() {
		return "", nil
	}
	return resp.GetRole(), nil
}
