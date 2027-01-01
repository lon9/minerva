package admin

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// platformAppliedServices reads IAM's copy of a Project's enabled services.
type platformAppliedServices interface {
	GetVersion(ctx context.Context, projectID string) (version int64, found bool, err error)
}

// WithPlatformAppliedServices makes GetAppliedProjectServices available.
// Without it the RPC is Unimplemented.
func WithPlatformAppliedServices(a platformAppliedServices) PlatformServerOption {
	return func(s *PlatformServer) { s.appliedServices = a }
}

// GetAppliedProjectServices returns the services_version IAM has applied for a
// Project (ADR-0100). Project Service asks it to tell whether an enablement has
// reached authorization; only a trusted system service may call it.
func (s *PlatformServer) GetAppliedProjectServices(ctx context.Context, req *iamv1.GetAppliedProjectServicesRequest) (*iamv1.GetAppliedProjectServicesResponse, error) {
	if _, err := s.requireTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.appliedServices == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "reading applied services is unavailable: it is not configured")
	}
	if _, err := uuid.Parse(req.GetProjectId()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "project_id must be a UUID")
	}
	version, found, err := s.appliedServices.GetVersion(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.GetAppliedProjectServicesResponse{Found: found, ServicesVersion: version}, nil
}
