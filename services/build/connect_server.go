package build

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/keyedlimit"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/kubeerr"
	"github.com/lon9/minerva/pkg/permcheck"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/proto/paas/build/v1/buildv1connect"
)

// buildOps is the subset of *Service the Connect handler needs.
type buildOps interface {
	TriggerBuild(ctx context.Context, in TriggerInput) (*paasv1beta1.Build, error)
	GetBuild(ctx context.Context, projectID, environmentID, buildID string) (*paasv1beta1.Build, error)
	CancelBuild(ctx context.Context, projectID, environmentID, buildID string) (*paasv1beta1.Build, error)
	GetBuildLogs(ctx context.Context, projectID, environmentID, buildID string) ([]byte, error)
	FollowBuildLogs(ctx context.Context, projectID, environmentID, buildID string, send func([]byte) error) error
	ListBuilds(ctx context.Context, projectID, environmentID, applicationID string, pageSize int, pageToken string) ([]paasv1beta1.Build, string, error)
}

// Server implements buildv1connect.BuildServiceHandler.
type Server struct {
	ops    buildOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
	// sharedImageHost is the platform registry whose other-project images
	// TriggerBuild checks for sharing (ADR-0132); empty disables the check.
	sharedImageHost string
	// clusterLookup routes a log stream to its workload cluster (ADR-0138).
	clusterLookup kubeclient.EnvironmentClusterLookup
	// uploads presigns source uploads (ADR-0164); nil disables CreateSourceUpload.
	uploads   sourceUploader
	follows   *keyedlimit.Limiter
	followMax time.Duration
}

var _ buildv1connect.BuildServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops buildOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, logger: slog.Default(),
		follows: keyedlimit.New(defaultFollowPerProject), followMax: defaultFollowMaxDuration}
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
	return permcheck.Require(ctx, s.logger, s.authz, "build", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) TriggerBuild(ctx context.Context, req *buildv1.TriggerBuildRequest) (*buildv1.Build, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBuildsCreate); err != nil {
		return nil, err
	}
	source, err := sourceFromProto(req.GetSource())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if source.Type == paasv1beta1.BuildSourceInline {
		// Only DeployFunction starts inline Builds (ADR-0114).
		return nil, s.connectError(ctx, invalidArgument("an inline source is only accepted by DeployFunction"))
	}
	if err := s.requireSharedImageReadable(ctx, req.GetProjectId(), source); err != nil {
		return nil, err
	}
	b, err := s.ops.TriggerBuild(ctx, TriggerInput{
		ProjectID:             req.GetProjectId(),
		EnvironmentID:         req.GetEnvironmentId(),
		ApplicationID:         req.GetApplicationId(),
		DestinationRepository: req.GetDestinationRepository(),
		Source:                source,
		Builder:               builderFromProto(req.GetBuilder()),
		TimeoutSeconds:        req.GetTimeoutSeconds(),
		RequestID:             req.GetRequestId(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionBuildTrigger, b.Name,
		buildEventMetadata(req.GetEnvironmentId(), b.Spec.ApplicationRef, string(b.Spec.Source.Type), b.Spec.Destination.Repository))
	return buildToProto(b), nil
}

func (s *Server) GetBuild(ctx context.Context, req *buildv1.GetBuildRequest) (*buildv1.Build, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBuildsRead); err != nil {
		return nil, err
	}
	b, err := s.ops.GetBuild(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetBuildId())
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	return buildToProto(b), nil
}

func (s *Server) CancelBuild(ctx context.Context, req *buildv1.CancelBuildRequest) (*buildv1.Build, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBuildsCancel); err != nil {
		return nil, err
	}
	b, err := s.ops.CancelBuild(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetBuildId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionBuildCancel, b.Name,
		buildEventMetadata(req.GetEnvironmentId(), b.Spec.ApplicationRef, string(b.Spec.Source.Type), b.Spec.Destination.Repository))
	return buildToProto(b), nil
}

func (s *Server) GetBuildLogs(ctx context.Context, req *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBuildsRead); err != nil {
		return nil, err
	}
	content, err := s.ops.GetBuildLogs(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetBuildId())
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	return &buildv1.GetBuildLogsResponse{Content: strings.ToValidUTF8(string(content), "\uFFFD")}, nil
}

func (s *Server) ListBuilds(ctx context.Context, req *buildv1.ListBuildsRequest) (*buildv1.ListBuildsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBuildsRead); err != nil {
		return nil, err
	}
	builds, next, err := s.ops.ListBuilds(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetApplicationId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.readError(ctx, err)
	}
	out := make([]*buildv1.Build, len(builds))
	for i := range builds {
		out[i] = buildToProto(&builds[i])
	}
	return &buildv1.ListBuildsResponse{Builds: out, NextPageToken: next}, nil
}

// readError is connectError for a read: an API server that is struggling is UNAVAILABLE, so the
// caller repeats the read instead of taking it for a fault.
func (s *Server) readError(ctx context.Context, err error) error {
	if ctx.Err() == nil && kubeerr.Transient(err) {
		return connecterr.Unavailable(ctx, s.logger, "build", err)
	}
	return s.connectError(ctx, err)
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
	case errors.Is(err, ErrBuildNotFound), errors.Is(err, ErrEnvironmentNotFound), errors.Is(err, ErrApplicationNotFound), errors.Is(err, ErrGitCredentialNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrLogNotFound), errors.Is(err, ErrBuildFinished):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrLogStoreUnavailable):
		// The cause names the bucket endpoint, so it is logged and not returned.
		s.logger.WarnContext(ctx, "build: log storage unreachable", "error", err)
		return connect.NewError(connect.CodeUnavailable, "build: log storage is unreachable; retry later or ask an operator")
	case errors.Is(err, ErrLogsDisabled):
		return connect.NewError(connect.CodeUnimplemented, err.Error()).WithCause(err)
	case errors.Is(err, ErrBuildQueueFull):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "build", err)
	}
}
