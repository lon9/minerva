package config

import (
	"context"
	"errors"
	"log/slog"

	"github.com/lon9/minerva/pkg/caller"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/permcheck"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	"github.com/lon9/minerva/proto/paas/config/v1/configv1connect"
)

// configOps is the subset of *Service the Connect handler needs.
type configOps interface {
	CreateConfigRevision(ctx context.Context, in CreateInput) (*paasv1beta1.ConfigRevision, error)
	GetConfigRevision(ctx context.Context, projectID, environmentID, name string) (*paasv1beta1.ConfigRevision, error)
	ListConfigRevisions(ctx context.Context, projectID, environmentID, configName string, pageSize int, pageToken string) ([]paasv1beta1.ConfigRevision, string, error)
	DeleteConfigRevision(ctx context.Context, projectID, environmentID, name string) (*paasv1beta1.ConfigRevision, error)
}

// Server implements configv1connect.ConfigServiceHandler.
type Server struct {
	ops    configOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
}

var _ configv1connect.ConfigServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops configOps, authz permcheck.Checker, opts ...ServerOption) *Server {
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
	return permcheck.Require(ctx, s.logger, s.authz, "config", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateConfigRevision(ctx context.Context, req *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionConfigsCreate); err != nil {
		return nil, err
	}
	rev, err := s.ops.CreateConfigRevision(ctx, CreateInput{
		ProjectID:     req.GetProjectId(),
		EnvironmentID: req.GetEnvironmentId(),
		ConfigName:    req.GetConfigName(),
		Data:          req.GetData(),
		SecretRefs:    secretRefsFromProto(req.GetSecretRefs()),
		Authorization: caller.RequestHeaders(ctx).Get("Authorization"),
		DatabaseRefs:  databaseRefsFromProto(req.GetDatabaseRefs()),
		KVRefs:        kvRefsFromProto(req.GetKvRefs()),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionConfigCreate, rev)
	return revisionToProto(rev), nil
}

func (s *Server) GetConfigRevision(ctx context.Context, req *configv1.GetConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionConfigsRead); err != nil {
		return nil, err
	}
	rev, err := s.ops.GetConfigRevision(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetConfigRevisionName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return revisionToProto(rev), nil
}

func (s *Server) ListConfigRevisions(ctx context.Context, req *configv1.ListConfigRevisionsRequest) (*configv1.ListConfigRevisionsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionConfigsRead); err != nil {
		return nil, err
	}
	revs, next, err := s.ops.ListConfigRevisions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetConfigName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*configv1.ConfigRevision, len(revs))
	for i := range revs {
		out[i] = revisionToProto(&revs[i])
	}
	return &configv1.ListConfigRevisionsResponse{ConfigRevisions: out, NextPageToken: next}, nil
}

func (s *Server) DeleteConfigRevision(ctx context.Context, req *configv1.DeleteConfigRevisionRequest) (*configv1.DeleteConfigRevisionResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionConfigsDelete); err != nil {
		return nil, err
	}
	rev, err := s.ops.DeleteConfigRevision(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetConfigRevisionName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionConfigDelete, rev)
	return &configv1.DeleteConfigRevisionResponse{}, nil
}

// connectError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	var notReady *envensure.NamespaceNotReadyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrConfigRevisionNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrSecretAccessDenied):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	case errors.Is(err, ErrSecretUnauthenticated):
		return connect.NewError(connect.CodeUnauthenticated, err.Error()).WithCause(err)
	case errors.Is(err, ErrSecretRateLimited):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	case errors.Is(err, ErrSecretServiceUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrConfigRevisionInUse), errors.Is(err, ErrSecretVersionUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrConflict):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "config", err)
	}
}
