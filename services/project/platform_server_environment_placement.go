package project

import (
	"context"
	"errors"
	"log/slog"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/caller"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// environmentPlacementReader reads one Environment, which carries its Project
// and the Project's workload cluster: *projectrepo.EnvironmentRepository.
type environmentPlacementReader interface {
	Get(ctx context.Context, id string) (projectrepo.Environment, error)
}

// WithEnvironmentPlacementReader enables GetEnvironmentPlacement. Without it
// the RPC returns Unimplemented.
func WithEnvironmentPlacementReader(r environmentPlacementReader) PlatformOption {
	return func(s *PlatformServer) { s.placements = r }
}

// GetEnvironmentPlacement resolves an Environment id to its Project and
// workload cluster (ADR-0132 Decision 4), so IAM can derive a Project agent
// from a Pod token's Namespace. It returns only that pairing. The guard is a
// trusted system service only; an unknown or deleted Environment is NotFound
// and the caller fails closed.
func (s *PlatformServer) GetEnvironmentPlacement(ctx context.Context, req *projectv1.GetEnvironmentPlacementRequest) (*projectv1.GetEnvironmentPlacementResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.placements == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "environment placement lookups are not enabled")
	}
	id := req.GetEnvironmentId()
	if _, err := uuid.Parse(id); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "environment_id must be a UUID")
	}
	env, err := s.placements.Get(ctx, id)
	if errors.Is(err, projectrepo.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, "environment not found")
	}
	if err != nil {
		slog.Error("project: get environment placement", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "internal error")
	}
	return &projectv1.GetEnvironmentPlacementResponse{ProjectId: env.ProjectID, ClusterId: env.ClusterID}, nil
}
