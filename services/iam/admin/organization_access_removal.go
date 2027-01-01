package admin

import (
	"context"
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// organizationAccessRemovalPageSize is how many Project ids are asked of Project
// Service, and removed in one statement, at a time.
const organizationAccessRemovalPageSize = 500

// organizationProjectLister lists the ids of the Projects an Organization owns
// (ProjectPlatformAdminService.ListProjectIdsByOrganization).
type organizationProjectLister interface {
	ListProjectIdsByOrganization(ctx context.Context, organizationID string, pageSize int, pageToken string) (ids []string, nextPageToken string, err error)
}

// userAccessRemover removes a user's RoleBindings and group memberships from the
// given Projects and returns the Projects that changed.
type userAccessRemover interface {
	DeleteUserAccessInProjects(ctx context.Context, userID string, projectIDs []string) ([]string, error)
}

// OrganizationAccessRemovalService removes an excluded member's access from the
// Projects of an Organization (ADR-0139): the RoleBindings and group memberships
// are the permission itself, so deleting them takes effect at once in IAM Authz
// even though the member's access token lives on for up to 10 minutes.
type OrganizationAccessRemovalService struct {
	projects organizationProjectLister
	removal  userAccessRemover
	cache    effectivePermissionsInvalidator
}

func NewOrganizationAccessRemovalService(projects organizationProjectLister, removal userAccessRemover, cache effectivePermissionsInvalidator) *OrganizationAccessRemovalService {
	return &OrganizationAccessRemovalService{projects: projects, removal: removal, cache: cache}
}

// Remove removes principalID's access from every Project organizationID owns and
// returns how many Projects changed. It is idempotent, and any failure is
// returned so the caller retries; a retry removes what is left.
func (s *OrganizationAccessRemovalService) Remove(ctx context.Context, organizationID, principalID string) (int, error) {
	changed := 0
	pageToken := ""
	for {
		ids, next, err := s.projects.ListProjectIdsByOrganization(ctx, organizationID, organizationAccessRemovalPageSize, pageToken)
		if err != nil {
			return changed, fmt.Errorf("admin: list projects of organization %s: %w", organizationID, err)
		}
		affected, err := s.removal.DeleteUserAccessInProjects(ctx, principalID, ids)
		if err != nil {
			return changed, fmt.Errorf("admin: remove user access in organization %s: %w", organizationID, err)
		}
		for _, projectID := range affected {
			if err := s.cache.InvalidateProject(ctx, projectID); err != nil {
				return changed, fmt.Errorf("admin: access removed but invalidating cache for project %s failed: %w", projectID, err)
			}
		}
		changed += len(affected)
		if next == "" {
			return changed, nil
		}
		pageToken = next
	}
}

// organizationAccessRemoval is what RemovePrincipalFromOrganization needs.
type organizationAccessRemoval interface {
	Remove(ctx context.Context, organizationID, principalID string) (int, error)
}

// WithPlatformOrganizationAccessRemoval makes RemovePrincipalFromOrganization
// available. Without it, or with a nil r, the RPC is Unimplemented.
func WithPlatformOrganizationAccessRemoval(r organizationAccessRemoval) PlatformServerOption {
	return func(s *PlatformServer) { s.organizationAccessRemoval = r }
}

// RemovePrincipalFromOrganization is called by Organization Service after it
// excluded a member (ADR-0139). Only a trusted system service may call it. A
// failure is Unavailable: the member is already excluded, and the caller reports
// it so the exclusion is retried (RemoveMember is idempotent).
func (s *PlatformServer) RemovePrincipalFromOrganization(ctx context.Context, req *iamv1.RemovePrincipalFromOrganizationRequest) (*iamv1.RemovePrincipalFromOrganizationResponse, error) {
	if _, err := s.requireTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.organizationAccessRemoval == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "removing a principal's access from an Organization is unavailable: it is not configured")
	}
	if req.GetOrganizationId() == "" || req.GetPrincipalId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "organization_id and principal_id are required")
	}
	count, err := s.organizationAccessRemoval.Remove(ctx, req.GetOrganizationId(), req.GetPrincipalId())
	if err != nil {
		s.logger.ErrorContext(ctx, "iam: remove principal access from organization", "organization_id", req.GetOrganizationId(), "principal_id", req.GetPrincipalId(), "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "removing the principal's access failed; retry")
	}
	return &iamv1.RemovePrincipalFromOrganizationResponse{AffectedProjectCount: int32(count)}, nil
}

// projectPlatformClient is the subset of projectv1.ProjectPlatformAdminServiceClient
// ProjectOrganizationDirectory needs.
type projectPlatformClient interface {
	ListProjectIdsByOrganization(ctx context.Context, in *projectv1.ListProjectIdsByOrganizationRequest, opts ...grpc.CallOption) (*projectv1.ListProjectIdsByOrganizationResponse, error)
}

// ProjectOrganizationDirectory implements organizationProjectLister over Project
// Service's ProjectPlatformAdminService, authenticated as IAM Admin's own trusted
// ServiceAccount.
type ProjectOrganizationDirectory struct {
	client projectPlatformClient
}

func NewProjectOrganizationDirectory(client projectPlatformClient) *ProjectOrganizationDirectory {
	return &ProjectOrganizationDirectory{client: client}
}

func (d *ProjectOrganizationDirectory) ListProjectIdsByOrganization(ctx context.Context, organizationID string, pageSize int, pageToken string) ([]string, string, error) {
	resp, err := d.client.ListProjectIdsByOrganization(ctx, &projectv1.ListProjectIdsByOrganizationRequest{
		OrganizationId: organizationID, PageSize: int32(pageSize), PageToken: pageToken,
	})
	if err != nil {
		return nil, "", err
	}
	return resp.GetProjectIds(), resp.GetNextPageToken(), nil
}
