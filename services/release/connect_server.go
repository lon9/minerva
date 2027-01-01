package release

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/permcheck"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	"github.com/lon9/minerva/proto/paas/release/v1/releasev1connect"
)

// releaseOps is the subset of *Service the Connect handler needs.
type releaseOps interface {
	CreateRelease(ctx context.Context, in CreateInput) (*paasv1beta1.Release, error)
	GetRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error)
	ListReleases(ctx context.Context, projectID, environmentID, applicationID string, pageSize int, pageToken string) ([]paasv1beta1.Release, string, error)
	PromoteRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error)
	RollbackRelease(ctx context.Context, projectID, environmentID, releaseID string) (*paasv1beta1.Release, error)
}

// Server implements releasev1connect.ReleaseServiceHandler.
type Server struct {
	ops    releaseOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
}

var _ releasev1connect.ReleaseServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops releaseOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// Authorisation is always on the request's project_id, and only afterwards does
// the service confirm the environment belongs to that project, so an
// unauthorised caller learns nothing about which ids exist.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "release", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateRelease(ctx context.Context, req *releasev1.CreateReleaseRequest) (*releasev1.Release, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionReleasesCreate); err != nil {
		return nil, err
	}
	container, err := containerFromProto(req.GetContainer())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	strategy, err := strategyFromProto(req.GetRolloutStrategy())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	r, err := s.ops.CreateRelease(ctx, CreateInput{
		ProjectID:       req.GetProjectId(),
		EnvironmentID:   req.GetEnvironmentId(),
		ApplicationID:   req.GetApplicationId(),
		BuildID:         req.GetBuildId(),
		ConfigRef:       req.GetConfigRef(),
		RequestID:       req.GetRequestId(),
		Container:       container,
		RolloutStrategy: strategy,
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionReleaseCreate, r)
	return releaseToProto(r), nil
}

func (s *Server) GetRelease(ctx context.Context, req *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionReleasesRead); err != nil {
		return nil, err
	}
	r, err := s.ops.GetRelease(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetReleaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return releaseToProto(r), nil
}

func (s *Server) ListReleases(ctx context.Context, req *releasev1.ListReleasesRequest) (*releasev1.ListReleasesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionReleasesRead); err != nil {
		return nil, err
	}
	releases, next, err := s.ops.ListReleases(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*releasev1.Release, len(releases))
	for i := range releases {
		out[i] = releaseToProto(&releases[i])
	}
	return &releasev1.ListReleasesResponse{Releases: out, NextPageToken: next}, nil
}

func (s *Server) PromoteRelease(ctx context.Context, req *releasev1.PromoteReleaseRequest) (*releasev1.Release, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionReleasesUpdate); err != nil {
		return nil, err
	}
	r, err := s.ops.PromoteRelease(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetReleaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionReleasePromote, r)
	return releaseToProto(r), nil
}

func (s *Server) RollbackRelease(ctx context.Context, req *releasev1.RollbackReleaseRequest) (*releasev1.Release, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionReleasesUpdate); err != nil {
		return nil, err
	}
	r, err := s.ops.RollbackRelease(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetReleaseId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionReleaseRollback, r)
	return releaseToProto(r), nil
}

// connectError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	var notReady *NamespaceNotReadyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrReleaseNotFound), errors.Is(err, ErrEnvironmentNotFound),
		errors.Is(err, ErrApplicationNotFound), errors.Is(err, ErrBuildNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrBuildNotSucceeded), errors.Is(err, ErrReleaseNotPromotable), errors.Is(err, ErrReleaseNotRollbackable), errors.Is(err, ErrRolloutInProgress):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	default:
		return connecterr.Internal(ctx, s.logger, "release", err)
	}
}
