package notification

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// The PLATFORM destination RPCs are for a human Operator only: they decide where
// Operator-scope notifications leave the platform (ADR-0135 Decision 3). They
// take no project_id and never call CheckPermission.

var platformTarget = destinationTarget{Scope: scopePlatform}

func (s *PlatformServer) platformDestinations(ctx context.Context, projectID string) (*DestinationDeps, error) {
	if err := caller.RequireOperatorFromContext(ctx); err != nil {
		return nil, err
	}
	d, err := s.query.destinations()
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "notification: project_id must be empty for a platform destination")
	}
	return d, nil
}

// CreateDestination registers a platform (Operator) destination.
func (s *PlatformServer) CreateDestination(ctx context.Context, req *notificationv1.CreateDestinationRequest) (*notificationv1.CreateDestinationResponse, error) {
	d, err := s.platformDestinations(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	return s.query.createDestination(ctx, req, d, platformTarget, platformAuditProjectID)
}

// ListDestinations lists the platform destinations.
func (s *PlatformServer) ListDestinations(ctx context.Context, req *notificationv1.ListDestinationsRequest) (*notificationv1.ListDestinationsResponse, error) {
	d, err := s.platformDestinations(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	return s.query.listDestinations(ctx, d, platformTarget)
}

// GetDestination returns one platform destination.
func (s *PlatformServer) GetDestination(ctx context.Context, req *notificationv1.GetDestinationRequest) (*notificationv1.GetDestinationResponse, error) {
	d, err := s.platformDestinations(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	return s.query.getDestination(ctx, d, platformTarget, req.GetDestinationId())
}

// UpdateDestination changes a platform destination.
func (s *PlatformServer) UpdateDestination(ctx context.Context, req *notificationv1.UpdateDestinationRequest) (*notificationv1.UpdateDestinationResponse, error) {
	d, err := s.platformDestinations(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	return s.query.updateDestination(ctx, req, d, platformTarget, platformAuditProjectID)
}

// DeleteDestination removes a platform destination.
func (s *PlatformServer) DeleteDestination(ctx context.Context, req *notificationv1.DeleteDestinationRequest) (*notificationv1.DeleteDestinationResponse, error) {
	d, err := s.platformDestinations(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	return s.query.deleteDestination(ctx, req, d, platformTarget, platformAuditProjectID)
}

// TestDestination sends one test message to a platform destination.
func (s *PlatformServer) TestDestination(ctx context.Context, req *notificationv1.TestDestinationRequest) (*notificationv1.TestDestinationResponse, error) {
	d, err := s.platformDestinations(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	return s.query.testDestination(ctx, req, d, platformTarget, platformAuditProjectID)
}
