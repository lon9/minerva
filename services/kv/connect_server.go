package kv

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/proto/paas/kv/v1/kvv1connect"
)

// kvOps is the subset of *Service the Connect handler needs.
type kvOps interface {
	CreateKVStore(ctx context.Context, in CreateInput) (*paasv1beta1.KVStore, error)
	GetKVStore(ctx context.Context, projectID, environmentID, kvID string) (*paasv1beta1.KVStore, error)
	ListKVStores(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.KVStore, string, error)
	UpdateKVStore(ctx context.Context, in UpdateInput) (*paasv1beta1.KVStore, error)
	DeleteKVStore(ctx context.Context, projectID, environmentID, kvID string) error
	StopKVStore(ctx context.Context, projectID, environmentID, kvID string) (*paasv1beta1.KVStore, error)
	StartKVStore(ctx context.Context, projectID, environmentID, kvID string) (*paasv1beta1.KVStore, error)
	ReferencingConfigRevisions(ctx context.Context, projectID, environmentID, kvID string) ([]string, error)
	GetConnectionInfo(ctx context.Context, projectID, environmentID, kvID string) (ConnectionInfo, error)
	ReadKVCredentials(ctx context.Context, projectID, environmentID, kvID string) (Credentials, error)
	RotateKVCredentials(ctx context.Context, projectID, environmentID, kvID string) error
}

var _ kvOps = (*Service)(nil)

// Server implements kvv1connect.KVServiceHandler.
type Server struct {
	ops    kvOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	logger *slog.Logger
}

var _ kvv1connect.KVServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (ADR-0012).
func NewServer(ops kvOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID. Authorisation is
// always on the request's project_id, and only afterwards does the service confirm the
// environment belongs to that project, so an unauthorised caller learns nothing about which ids
// exist. Every RPC calls it first.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "kv", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateKVStore(ctx context.Context, req *kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCreate); err != nil {
		return nil, err
	}
	plan, err := planFromProto(req.GetPlan())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	eviction, err := evictionFromProto(req.GetEvictionPolicy())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	kv, err := s.ops.CreateKVStore(ctx, CreateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(),
		Name: req.GetName(), DisplayName: req.GetDisplayName(), Plan: plan, EvictionPolicy: eviction,
		Labels: req.GetLabels(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionCreate, kv.Name, kvEventMetadata(req.GetEnvironmentId(), kv))
	return kvToProto(kv), nil
}

func (s *Server) GetKVStore(ctx context.Context, req *kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	kv, err := s.ops.GetKVStore(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return kvToProto(kv), nil
}

func (s *Server) ListKVStores(ctx context.Context, req *kvv1.ListKVStoresRequest) (*kvv1.ListKVStoresResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	kvs, next, err := s.ops.ListKVStores(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*kvv1.KVStore, len(kvs))
	for i := range kvs {
		out[i] = kvToProto(&kvs[i])
	}
	return &kvv1.ListKVStoresResponse{KvStores: out, NextPageToken: next}, nil
}

func (s *Server) UpdateKVStore(ctx context.Context, req *kvv1.UpdateKVStoreRequest) (*kvv1.KVStore, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionUpdate); err != nil {
		return nil, err
	}
	kv, err := s.ops.UpdateKVStore(ctx, UpdateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), KVID: req.GetKvStoreId(),
		Resource: req.GetResource(), UpdateMask: req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	changed := slices.Clone(req.GetUpdateMask().GetPaths())
	slices.Sort(changed)
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionUpdate, kv.Name,
		kvEventMetadata(req.GetEnvironmentId(), kv, "changed_fields", strings.Join(slices.Compact(changed), ",")))
	return kvToProto(kv), nil
}

func (s *Server) DeleteKVStore(ctx context.Context, req *kvv1.DeleteKVStoreRequest) (*kvv1.DeleteKVStoreResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionDelete); err != nil {
		return nil, err
	}
	if err := s.ops.DeleteKVStore(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionDelete, req.GetKvStoreId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	referers := s.referencingConfigRevisions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	return &kvv1.DeleteKVStoreResponse{ReferencingConfigRevisions: referers}, nil
}

func (s *Server) StopKVStore(ctx context.Context, req *kvv1.StopKVStoreRequest) (*kvv1.KVStore, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionStop); err != nil {
		return nil, err
	}
	kv, err := s.ops.StopKVStore(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionStop, kv.Name, eventMetadata("environment_id", req.GetEnvironmentId()))
	return kvToProto(kv), nil
}

func (s *Server) StartKVStore(ctx context.Context, req *kvv1.StartKVStoreRequest) (*kvv1.KVStore, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionStart); err != nil {
		return nil, err
	}
	kv, err := s.ops.StartKVStore(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionStart, kv.Name, eventMetadata("environment_id", req.GetEnvironmentId()))
	return kvToProto(kv), nil
}

func (s *Server) GetConnectionInfo(ctx context.Context, req *kvv1.GetConnectionInfoRequest) (*kvv1.ConnectionInfo, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRead); err != nil {
		return nil, err
	}
	info, err := s.ops.GetConnectionInfo(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &kvv1.ConnectionInfo{Host: info.Host, Port: info.Port, User: info.User, CaCert: info.CACert, Uri: info.URI}, nil
}

// ReadKVCredentials is the only RPC that returns the password. Each successful call is its own
// audit event; the event never carries the secret.
func (s *Server) ReadKVCredentials(ctx context.Context, req *kvv1.ReadKVCredentialsRequest) (*kvv1.KVCredentials, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCredentialsRead); err != nil {
		return nil, err
	}
	creds, err := s.ops.ReadKVCredentials(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionCredentialsRead, req.GetKvStoreId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	return &kvv1.KVCredentials{User: creds.User, Password: creds.Password, Uri: creds.URI}, nil
}

// RotateKVCredentials replaces the password and restarts the Pod, which empties the store.
func (s *Server) RotateKVCredentials(ctx context.Context, req *kvv1.RotateKVCredentialsRequest) (*kvv1.RotateKVCredentialsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCredentialsRotate); err != nil {
		return nil, err
	}
	if err := s.ops.RotateKVCredentials(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	recordEvent(ctx, s.audit, req.GetProjectId(), auditActionCredentialsRotate, req.GetKvStoreId(), eventMetadata("environment_id", req.GetEnvironmentId()))
	referers := s.referencingConfigRevisions(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetKvStoreId())
	return &kvv1.RotateKVCredentialsResponse{ReferencingConfigRevisions: referers}, nil
}

// referencingConfigRevisions is a warning for an operation that already succeeded, so a failure
// to compute it is logged and reported as "none found" rather than failing the operation.
func (s *Server) referencingConfigRevisions(ctx context.Context, projectID, environmentID, kvID string) []string {
	names, err := s.ops.ReferencingConfigRevisions(ctx, projectID, environmentID, kvID)
	if err != nil {
		s.logger.WarnContext(ctx, "kv: list config revisions referencing kvstore", "kv_store_id", kvID, "error", err)
		return nil
	}
	return names
}

// connectError maps service errors to Connect codes. The text of an unexpected error is logged
// server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	var notReady *envensure.NamespaceNotReadyError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &notReady):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrKVStoreNotFound), errors.Is(err, envensure.ErrEnvironmentNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrDuplicateName):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrQuotaExceeded), errors.Is(err, ErrLimitExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrProjectNotActive), errors.Is(err, ErrKVStoreDeleting):
		return connecterr.WithReason(connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err), connecterr.ReasonStateConflict)
	case errors.Is(err, fieldmask.ErrImmutable), errors.Is(err, ErrCredentialsUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrConflict), errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, s.logger, "kv", err)
	}
}
