package main

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/svcauth"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/manifest"
)

// organizationCacheTTL: a Project does not move between Organizations, so this
// only bounds how long a removed one is remembered.
const organizationCacheTTL = 5 * time.Minute

// platformOrganizations asks Project Service and Organization Admin with this
// service's own trusted ServiceAccount.
type platformOrganizations struct {
	projects projectv1.ProjectPlatformAdminServiceClient
	members  organizationv1.OrganizationPlatformAdminServiceClient
}

var _ manifest.Organizations = platformOrganizations{}

func (p platformOrganizations) OrganizationOf(ctx context.Context, projectID string) (string, error) {
	resp, err := p.projects.GetProjectOrganizations(ctx, &projectv1.GetProjectOrganizationsRequest{ProjectIds: []string{projectID}})
	if err != nil {
		return "", fmt.Errorf("get project organization: %w", err)
	}
	return resp.GetOrganizationIds()[projectID], nil
}

func (p platformOrganizations) Closing(ctx context.Context, projectID string) (bool, error) {
	resp, err := p.projects.GetProjectState(ctx, &projectv1.GetProjectStateRequest{ProjectId: projectID})
	if err != nil {
		return false, fmt.Errorf("get project state: %w", err)
	}
	return resp.GetDeleteRequested() || resp.GetDeleting() || resp.GetDeleted(), nil
}

func (p platformOrganizations) Role(ctx context.Context, organizationID, principalID string) (string, error) {
	resp, err := p.members.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{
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

// newOrganizations dials both platform APIs. It returns nil, and no error, when
// they are not configured: templates then stay within their Project.
func newOrganizations(ctx context.Context, cfg config) (manifest.Organizations, func(), error) {
	if cfg.OrganizationPlatformAdminAddr == "" {
		return nil, func() {}, nil
	}
	dial := func(addr string) (*grpc.ClientConn, error) {
		return svcauth.Dial(ctx, addr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience)
	}
	projects, err := dial(cfg.ProjectPlatformAdminAddr)
	if err != nil {
		return nil, nil, fmt.Errorf("dial project platform admin %s: %w", cfg.ProjectPlatformAdminAddr, err)
	}
	members, err := dial(cfg.OrganizationPlatformAdminAddr)
	if err != nil {
		_ = projects.Close()
		return nil, nil, fmt.Errorf("dial organization platform admin %s: %w", cfg.OrganizationPlatformAdminAddr, err)
	}
	cached := manifest.CacheOrganizations(platformOrganizations{
		projects: projectv1.NewProjectPlatformAdminServiceClient(projects),
		members:  organizationv1.NewOrganizationPlatformAdminServiceClient(members),
	}, organizationCacheTTL, time.Now)
	return cached, func() { _ = projects.Close(); _ = members.Close() }, nil
}
