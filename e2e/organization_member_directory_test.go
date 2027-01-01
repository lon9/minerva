package e2e

import (
	"context"

	"github.com/lon9/minerva/db/organizationrepo"
)

// defaultOrganizationMemberPageSize mirrors the page size Organization Service's
// PlatformServer falls back to when the request carries none.
const defaultOrganizationMemberPageSize = 50

// organizationMemberDirectory stands in for admin.OrganizationMemberDirectory
// in e2e tests: it answers IAM Admin's membership questions straight from a real
// Organization Service Postgres (organizationrepo.MemberRepository), skipping
// only the authenticated gRPC hop to OrganizationPlatformAdminService, whose
// bearer-token auth needs a real token issuer.
type organizationMemberDirectory struct {
	members *organizationrepo.MemberRepository
}

func (d organizationMemberDirectory) CheckMembership(ctx context.Context, organizationID, principalID string) (bool, error) {
	return d.members.IsMember(ctx, organizationID, principalID)
}

func (d organizationMemberDirectory) ListMemberPrincipalIDs(ctx context.Context, organizationID string, pageSize int, pageToken string) ([]string, string, error) {
	if pageSize <= 0 {
		pageSize = defaultOrganizationMemberPageSize
	}
	members, next, err := d.members.ListMembers(ctx, organizationID, pageSize, pageToken)
	if err != nil {
		return nil, "", err
	}
	ids := make([]string, len(members))
	for i, m := range members {
		ids[i] = m.PrincipalID
	}
	return ids, next, nil
}
