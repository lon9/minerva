package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/taskowner"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/proto/paas/storage/v1/storagev1connect"
)

// bucketOps is the subset of *Service the Connect handler needs.
type bucketOps interface {
	CreateBucket(ctx context.Context, projectID, name, environmentRef string, labels map[string]string, taskID string) (*paasv1beta1.Bucket, error)
	GetBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error)
	ListBuckets(ctx context.Context, projectID string, pageSize int, pageToken string) ([]paasv1beta1.Bucket, string, error)
	DeleteBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error)
	RestoreBucket(ctx context.Context, projectID, name string) (*paasv1beta1.Bucket, error)
	UpdateBucketLabels(ctx context.Context, projectID, name string, labels map[string]string, tag string) (*paasv1beta1.Bucket, error)
	GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error)
}

// credentialBroker issues bucket-scoped temporary credentials (Service does).
type credentialBroker interface {
	GetStorageCredentials(ctx context.Context, projectID, bucketName string, accesses []DataAccess) (Credentials, error)
}

// Server implements storagev1connect.StorageServiceHandler.
type Server struct {
	ops     bucketOps
	broker  credentialBroker
	objects objectOps
	authz   permcheck.Checker
	audit   auditlog.Recorder
	// notifications defaults to platformevents.Discard (WithNotificationRecorder).
	notifications platformevents.Recorder
	logger        *slog.Logger
	// tasks checks the task_id of a create; nil refuses one.
	tasks taskowner.Checker
}

var _ storagev1connect.StorageServiceHandler = (*Server)(nil)

// WithTaskChecker lets resources be created for a Task (ADR-0157). A nil
// checker refuses a task_id.
func WithTaskChecker(checker taskowner.Checker) ServerOption {
	return func(s *Server) { s.tasks = checker }
}

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops bucketOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, audit: auditlog.Discard, notifications: platformevents.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// Authorisation is always on the request's project_id, and only afterwards
// does the service look at any bucket, so an unauthorised caller learns
// nothing about which buckets exist.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "storage", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) CreateBucket(ctx context.Context, req *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsCreate); err != nil {
		return nil, err
	}
	projectID, taskID := req.GetProjectId(), req.GetTaskId()
	// What a Task owns is deleted without anyone asking again, so creating it
	// needs the permission to delete it (ADR-0157).
	if taskID != "" {
		if err := s.requirePermission(ctx, projectID, PermissionBucketsDelete); err != nil {
			return nil, err
		}
	}
	b, err := taskowner.Create(ctx, s.tasks, projectID, taskID,
		func() (*paasv1beta1.Bucket, error) {
			return s.ops.CreateBucket(ctx, projectID, req.GetName(), req.GetEnvironmentRef(), req.GetLabels(), taskID)
		},
		func(ctx context.Context, b *paasv1beta1.Bucket) error {
			_, err := s.ops.DeleteBucket(ctx, projectID, b.Name)
			return err
		})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionBucketCreate, b.Name, bucketEventMetadata(b.Spec.EnvironmentRef))
	return bucketToProto(b), nil
}

func (s *Server) GetBucket(ctx context.Context, req *storagev1.GetBucketRequest) (*storagev1.Bucket, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsRead); err != nil {
		return nil, err
	}
	b, err := s.ops.GetBucket(ctx, req.GetProjectId(), req.GetBucketName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return bucketToProto(b), nil
}

func (s *Server) GetLimits(ctx context.Context, req *storagev1.GetLimitsRequest) (*storagev1.GetLimitsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsRead); err != nil {
		return nil, err
	}
	limits, err := s.ops.GetLimits(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*commonv1.ResourceLimit, 0, len(limits))
	for _, l := range limits {
		out = append(out, &commonv1.ResourceLimit{Resource: l.Resource, Limit: int32(l.Limit), Used: int32(l.Used)})
	}
	return &storagev1.GetLimitsResponse{Limits: out}, nil
}

func (s *Server) ListBuckets(ctx context.Context, req *storagev1.ListBucketsRequest) (*storagev1.ListBucketsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsRead); err != nil {
		return nil, err
	}
	buckets, next, err := s.ops.ListBuckets(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*storagev1.Bucket, len(buckets))
	for i := range buckets {
		out[i] = bucketToProto(&buckets[i])
	}
	return &storagev1.ListBucketsResponse{Buckets: out, NextPageToken: next}, nil
}

func (s *Server) DeleteBucket(ctx context.Context, req *storagev1.DeleteBucketRequest) (*storagev1.DeleteBucketResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsDelete); err != nil {
		return nil, err
	}
	b, err := s.ops.DeleteBucket(ctx, req.GetProjectId(), req.GetBucketName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionBucketDelete, b.Name, bucketEventMetadata(b.Spec.EnvironmentRef))
	s.recordBucketNotification(ctx, notificationEventTypeBucketDeleteRequested, platformevents.SeverityWarning, req.GetProjectId(), b.Name)
	return &storagev1.DeleteBucketResponse{Bucket: bucketToProto(b)}, nil
}

// UpdateBucket changes the labels of a Bucket: "labels" is the only path an update_mask may
// name, since a bucket's settings are fixed at creation. It needs the buckets.write permission
// like RestoreBucket.
func (s *Server) UpdateBucket(ctx context.Context, req *storagev1.UpdateBucketRequest) (*storagev1.Bucket, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsUpdate); err != nil {
		return nil, err
	}
	resource := req.GetResource()
	if resource == nil {
		resource = &storagev1.Bucket{}
	}
	if err := managedlabel.RequireLabelsOnlyMask(resource, req.GetUpdateMask()); err != nil {
		return nil, s.connectError(ctx, fmt.Errorf("%w: %w", ErrInvalidArgument, err))
	}
	b, err := s.ops.UpdateBucketLabels(ctx, req.GetProjectId(), req.GetBucketName(), resource.GetLabels(), resource.GetEtag())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionBucketUpdate, b.Name, bucketEventMetadata(b.Spec.EnvironmentRef))
	return bucketToProto(b), nil
}

func (s *Server) RestoreBucket(ctx context.Context, req *storagev1.RestoreBucketRequest) (*storagev1.Bucket, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionBucketsUpdate); err != nil {
		return nil, err
	}
	b, err := s.ops.RestoreBucket(ctx, req.GetProjectId(), req.GetBucketName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionBucketRestore, b.Name, bucketEventMetadata(b.Spec.EnvironmentRef))
	s.recordBucketNotification(ctx, notificationEventTypeBucketRestored, platformevents.SeverityInfo, req.GetProjectId(), b.Name)
	return bucketToProto(b), nil
}

// WithCredentialBroker enables GetStorageCredentials. Without it the RPC
// answers UNAVAILABLE.
func WithCredentialBroker(b credentialBroker) ServerOption {
	return func(s *Server) { s.broker = b }
}

// GetStorageCredentials requires the data permission of every requested access
// before any credential is issued: holding read never yields write or delete.
func (s *Server) GetStorageCredentials(ctx context.Context, req *storagev1.GetStorageCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	accesses, err := dataAccesses(req.GetAccesses())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	for _, a := range accesses {
		key, _ := a.PermissionKey()
		if err := s.requirePermission(ctx, req.GetProjectId(), key); err != nil {
			return nil, err
		}
	}
	if s.broker == nil {
		return nil, s.connectError(ctx, ErrCredentialsUnavailable)
	}
	creds, err := s.broker.GetStorageCredentials(ctx, req.GetProjectId(), req.GetBucketName(), accesses)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordEvent(ctx, req.GetProjectId(), auditActionCredentialsIssue, req.GetBucketName(), credentialsEventMetadata(accesses))
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
		ExpireTime:      timestamppb.New(creds.Expiration),
		PhysicalBucket:  creds.PhysicalBucket,
		S3Endpoint:      creds.S3Endpoint,
	}, nil
}

// dataAccesses converts the wire enum, rejecting an empty list and any value
// that is not a known access, and dropping duplicates.
func dataAccesses(in []storagev1.DataAccess) ([]DataAccess, error) {
	if len(in) == 0 {
		return nil, invalidArgument("at least one access is required")
	}
	out := make([]DataAccess, 0, len(in))
	seen := map[DataAccess]bool{}
	for _, a := range in {
		var d DataAccess
		switch a {
		case storagev1.DataAccess_DATA_ACCESS_READ:
			d = DataAccessRead
		case storagev1.DataAccess_DATA_ACCESS_WRITE:
			d = DataAccessWrite
		case storagev1.DataAccess_DATA_ACCESS_DELETE:
			d = DataAccessDelete
		default:
			return nil, invalidArgument("unknown access %v", a)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

// connectError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func (s *Server) connectError(ctx context.Context, err error) error {
	return mapError(ctx, s.logger, err)
}

// mapError is connectError's body, shared with PlatformServer.
func mapError(ctx context.Context, logger *slog.Logger, err error) error {
	if refused := taskowner.ConnectError(err); refused != nil {
		return refused
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrBucketNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrBucketAlreadyExists):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrBucketQuotaExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrConflict), errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, ErrObjectNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrObjectTooLarge):
		return connect.NewError(connect.CodeFailedPrecondition, ErrObjectTooLarge.Error()).WithCause(ErrObjectTooLarge)
	case errors.Is(err, ErrObjectStoreUnavailable):
		// An ended request is the caller's doing, not the store's.
		if ctx.Err() != nil {
			return connecterr.Internal(ctx, logger, "storage", err)
		}
		logger.ErrorContext(ctx, "storage: object store unavailable", "error", err)
		return connect.NewError(connect.CodeUnavailable, ErrObjectStoreUnavailable.Error()).WithCause(ErrObjectStoreUnavailable)
	case errors.Is(err, ErrBucketNotReady):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrCredentialsUnavailable):
		logger.ErrorContext(ctx, "storage: credential issuing unavailable", "error", err)
		return connect.NewError(connect.CodeUnavailable, ErrCredentialsUnavailable.Error()).WithCause(ErrCredentialsUnavailable)
	case errors.Is(err, ErrSystemBucketsUnavailable):
		return connect.NewError(connect.CodeUnavailable, ErrSystemBucketsUnavailable.Error()).WithCause(ErrSystemBucketsUnavailable)
	default:
		return connecterr.Internal(ctx, logger, "storage", err)
	}
}
