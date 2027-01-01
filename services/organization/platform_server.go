package organization

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/connecterr"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
)

// errNoAuthenticatedCaller is returned when a PlatformServer RPC runs with
// no Caller in its context - NewPlatformAuthInterceptor (platform_auth.go)
// did not run, which a correctly wired cmd/organization-admin never allows.
// Fails closed the same way a missing ForwardAuth header used to.
var errNoAuthenticatedCaller = errors.New("organization: missing authenticated caller (auth interceptor not wired)")

// PlatformOrganizationID is the fixed-ID "platform Organization"
// (ADR-0058's 2026-09-25 追記), seeded by
// db/organization/migrations/000003_seed_platform_organization and also the
// organization_id services/project.InternalProjectID is seeded with
// (Project Service's own db/project/migrations/000003). It is not
// configurable: like services/project.InternalProjectID, it is a
// cross-service contract, not a deployment-time choice.
const PlatformOrganizationID = "00000000-0000-0000-0000-000000000001"

// platformMemberRepo is the subset of *organizationrepo.MemberRepository
// PlatformServer needs.
type platformMemberRepo interface {
	GetMember(ctx context.Context, organizationID, principalID string) (organizationrepo.Member, error)
	ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error)
	ListMembers(ctx context.Context, organizationID string, pageSize int, pageToken string) ([]organizationrepo.Member, string, error)
	EnsureMember(ctx context.Context, organizationID, principalID, role string) error
}

// PlatformServer implements OrganizationPlatformAdminService (design doc
// 3.2節): internal-only RPCs that Project Service calls from CreateProject
// (CheckMembership) and ListProjects (ListOrganizationIDsForPrincipal),
// served on cmd/organization-admin's internal-only listener (Phase 4), never
// behind the public Traefik entrypoint. Guarded by
// caller.RequireTrustedSystemService (ADR-0049's claim-based Caller判定,
// mirroring services/notification's ServiceOperatorServer) rather than
// organization_members - unlike the public Server, the authenticated caller
// here is Project Service itself, not the end-user principal being checked,
// so ADR-0058's self-contained membership model governs only what this RPC
// answers, not who may ask it.
type PlatformServer struct {
	organizationv1connect.UnimplementedOrganizationPlatformAdminServiceHandler
	members platformMemberRepo
}

var _ organizationv1connect.OrganizationPlatformAdminServiceHandler = (*PlatformServer)(nil)

func NewPlatformServer(members platformMemberRepo) *PlatformServer {
	return &PlatformServer{members: members}
}

// CheckMembership reports whether req.Msg.GetPrincipalId() belongs to
// req.Msg.GetOrganizationId() and, if so, the role it holds ("owner" or
// "member"). Project Service's CreateProject only reads is_member; the AI
// service reads role to allow owner-only operations (ADR-0128).
func (s *PlatformServer) CheckMembership(ctx context.Context, req *organizationv1.CheckMembershipRequest) (*organizationv1.CheckMembershipResponse, error) {
	c, ok := callerFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errNoAuthenticatedCaller.Error()).WithCause(errNoAuthenticatedCaller)
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	m, err := s.members.GetMember(ctx, req.GetOrganizationId(), req.GetPrincipalId())
	if errors.Is(err, organizationrepo.ErrNotFound) {
		return &organizationv1.CheckMembershipResponse{}, nil
	}
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "organization", err)
	}
	return &organizationv1.CheckMembershipResponse{IsMember: true, Role: m.Role}, nil
}

// ListOrganizationIDsForPrincipal returns every Organization ID
// req.Msg.GetPrincipalId() belongs to - Project Service's ListProjects uses
// this to filter its own results (design doc 3.2節, replacing the "全件返却"
// YAGNI placeholder once Phase 5 wires it up).
func (s *PlatformServer) ListOrganizationIDsForPrincipal(ctx context.Context, req *organizationv1.ListOrganizationIDsForPrincipalRequest) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error) {
	c, ok := callerFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errNoAuthenticatedCaller.Error()).WithCause(errNoAuthenticatedCaller)
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	ids, err := s.members.ListOrganizationIDsForPrincipal(ctx, req.GetPrincipalId())
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "organization", err)
	}
	return &organizationv1.ListOrganizationIDsForPrincipalResponse{OrganizationIds: ids}, nil
}

// EnsurePlatformOrganizationMembership adds req.Msg.GetPrincipalId() as
// owner of the fixed PlatformOrganizationID. It is called by IAM Admin's
// login callback (hydralogin.CallbackHandler, mirroring its existing
// Operators/ProjectAdmins granters) whenever the bootstrap Platform
// Operator (IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL) logs in - safe to call on
// every such login the same way those granters are, since EnsureMember is
// idempotent.
func (s *PlatformServer) EnsurePlatformOrganizationMembership(ctx context.Context, req *organizationv1.EnsurePlatformOrganizationMembershipRequest) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error) {
	c, ok := callerFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errNoAuthenticatedCaller.Error()).WithCause(errNoAuthenticatedCaller)
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if err := s.members.EnsureMember(ctx, PlatformOrganizationID, req.GetPrincipalId(), "owner"); err != nil {
		return nil, connecterr.Internal(ctx, nil, "organization", err)
	}
	return &organizationv1.EnsurePlatformOrganizationMembershipResponse{}, nil
}

// ListMemberPrincipalIDs returns one page of req.Msg.GetOrganizationId()'s
// member principal_ids, for IAM Admin's ListUsers(organization_id): IAM keeps
// owning the User rows (email etc.) and asks this service only which of them
// belong to the Organization, so no User outside it is ever returned. The
// caller (IAM Admin) has already verified, via CheckMembership, that the
// end-user asking is a member of that Organization.
func (s *PlatformServer) ListMemberPrincipalIDs(ctx context.Context, req *organizationv1.ListMemberPrincipalIDsRequest) (*organizationv1.ListMemberPrincipalIDsResponse, error) {
	c, ok := callerFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errNoAuthenticatedCaller.Error()).WithCause(errNoAuthenticatedCaller)
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	members, nextPageToken, err := s.members.ListMembers(ctx, req.GetOrganizationId(), clampPageSize(int(req.GetPageSize())), req.GetPageToken())
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "organization", err)
	}
	ids := make([]string, len(members))
	for i, m := range members {
		ids[i] = m.PrincipalID
	}
	return &organizationv1.ListMemberPrincipalIDsResponse{PrincipalIds: ids, NextPageToken: nextPageToken}, nil
}
