package admin

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// organizationPlatformAdminClient is the subset of
// organizationv1.OrganizationPlatformAdminServiceClient
// PlatformOrganizationMembershipService needs.
type organizationPlatformAdminClient interface {
	EnsurePlatformOrganizationMembership(ctx context.Context, in *organizationv1.EnsurePlatformOrganizationMembershipRequest, opts ...grpc.CallOption) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error)
}

// PlatformOrganizationMembershipService grants a user_id owner membership in
// the fixed platform Organization (services/organization.PlatformOrganizationID,
// ADR-0058's 2026-09-25 追記 2件目) by calling Organization Service's
// OrganizationPlatformAdminService over gRPC, authenticated as IAM Admin's
// own trusted ServiceAccount (cmd/iam-admin dials this the same way
// cmd/project-admin's dialOrganizationPlatformAdmin does). Unlike
// InternalProjectAdminService, which writes IAM's own role_bindings table
// directly, this data lives in Organization Service's own database, so a
// cross-service call is unavoidable.
// hydralogin.CallbackHandler.OrganizationMembers calls Grant alongside
// registering the bootstrap Platform Operator and granting internal-Project
// admin (design doc 10.4).
type PlatformOrganizationMembershipService struct {
	client organizationPlatformAdminClient
}

func NewPlatformOrganizationMembershipService(client organizationPlatformAdminClient) *PlatformOrganizationMembershipService {
	return &PlatformOrganizationMembershipService{client: client}
}

// Grant is safe to call on every login (EnsurePlatformOrganizationMembership
// is itself idempotent server-side, MemberRepository.EnsureMember's blind
// ON CONFLICT DO NOTHING upsert) - no already-exists error to special-case,
// unlike InternalProjectAdminService.Grant's repo.ErrRoleBindingAlreadyExists.
func (s *PlatformOrganizationMembershipService) Grant(ctx context.Context, userID string) error {
	if _, err := s.client.EnsurePlatformOrganizationMembership(ctx, &organizationv1.EnsurePlatformOrganizationMembershipRequest{PrincipalId: userID}); err != nil {
		return fmt.Errorf("admin: grant platform organization membership: %w", err)
	}
	return nil
}
