package project

import (
	"context"
	"log/slog"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// projectOrganizationReader resolves Projects to their Organization. Projects
// it does not know are absent from the result.
type projectOrganizationReader interface {
	OrganizationIDs(ctx context.Context, projectIDs []string) (map[string]string, error)
}

// WithProjectOrganizationReader enables GetProjectOrganizations. Without it the
// RPC returns Unimplemented.
func WithProjectOrganizationReader(r projectOrganizationReader) PlatformOption {
	return func(s *PlatformServer) { s.organizations = r }
}

// GetProjectOrganizations resolves which Organization each Project belongs to
// (ADR-0123), so Metering can stamp usage rows with the owning Organization at
// collection time. It returns nothing but that pairing, and the guard is an
// Operator or a trusted system service (ADR-0127), as for the other read-only
// platform lookups.
func (s *PlatformServer) GetProjectOrganizations(ctx context.Context, req *projectv1.GetProjectOrganizationsRequest) (*projectv1.GetProjectOrganizationsResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.organizations == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "project organization lookups are not enabled")
	}
	projectIDs, err := normalizeIDs("project_ids", req.GetProjectIds())
	if err != nil {
		return nil, err
	}
	if len(projectIDs) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "project_ids is required")
	}
	orgs, err := s.organizations.OrganizationIDs(ctx, projectIDs)
	if err != nil {
		slog.Error("project: get project organizations", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "internal error")
	}
	return &projectv1.GetProjectOrganizationsResponse{OrganizationIds: orgs}, nil
}
