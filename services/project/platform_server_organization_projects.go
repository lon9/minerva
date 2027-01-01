package project

import (
	"context"
	"log/slog"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// maxOrganizationProjectsPageSize is the largest page ListProjectIdsByOrganization
// returns, and its default.
const maxOrganizationProjectsPageSize = 500

// organizationProjectLister lists the ids of the Projects an Organization owns,
// deleted ones included, ordered by id.
type organizationProjectLister interface {
	ListProjectIdsByOrganization(ctx context.Context, organizationID string, pageSize int, pageToken string) (ids []string, nextPageToken string, err error)
}

// WithOrganizationProjectLister enables ListProjectIdsByOrganization. Without it
// the RPC returns Unimplemented.
func WithOrganizationProjectLister(l organizationProjectLister) PlatformOption {
	return func(s *PlatformServer) { s.organizationProjects = l }
}

// ListProjectIdsByOrganization returns the ids of an Organization's Projects so
// IAM can remove an excluded member's RoleBindings from all of them (ADR-0139).
// It returns ids only, and only a trusted system service may ask.
func (s *PlatformServer) ListProjectIdsByOrganization(ctx context.Context, req *projectv1.ListProjectIdsByOrganizationRequest) (*projectv1.ListProjectIdsByOrganizationResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.organizationProjects == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "organization project listing is not enabled")
	}
	if _, err := uuid.Parse(req.GetOrganizationId()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "organization_id must be a UUID")
	}
	pageSize := int(req.GetPageSize())
	if pageSize <= 0 || pageSize > maxOrganizationProjectsPageSize {
		pageSize = maxOrganizationProjectsPageSize
	}
	ids, next, err := s.organizationProjects.ListProjectIdsByOrganization(ctx, req.GetOrganizationId(), pageSize, req.GetPageToken())
	if err != nil {
		slog.Error("project: list project ids by organization", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "internal error")
	}
	return &projectv1.ListProjectIdsByOrganizationResponse{ProjectIds: ids, NextPageToken: next}, nil
}
