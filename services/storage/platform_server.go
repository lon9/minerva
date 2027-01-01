package storage

import (
	"context"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/caller"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/proto/paas/storage/v1/storagev1connect"
)

// systemBucketOps is the subset of *SystemBucketService the handler needs.
type systemBucketOps interface {
	Ensure(ctx context.Context, serviceName, purpose string, versioning bool) (string, error)
	Credentials(ctx context.Context, serviceName, purpose, prefix string, accesses []DataAccess) (Credentials, error)
	ExpirePrefix(ctx context.Context, serviceName, purpose, prefix string, days int32) error
}

// PlatformServer implements StoragePlatformAdminService (ADR-0092). The guard
// is the trusted_system_service status (ADR-0025, read from ForwardAuth's
// headers) together with a non-empty service name: no IAM CheckPermission call
// is made. The service name is the bucket namespace, and it comes from the
// authenticated Caller, never from a request field. cmd/storage-admin must only
// reach this handler through the internal listener, never the public one.
type PlatformServer struct {
	storagev1connect.UnimplementedStoragePlatformAdminServiceHandler
	ops    systemBucketOps
	tenant tenantBucketCredentials
	logger *slog.Logger
}

// tenantBucketCredentials is the subset of *Service GetBucketReadCredentials needs.
type tenantBucketCredentials interface {
	GetStorageCredentials(ctx context.Context, projectID, bucketName string, accesses []DataAccess) (Credentials, error)
}

// PlatformOption configures a PlatformServer.
type PlatformOption func(*PlatformServer)

// WithTenantBucketCredentials enables GetBucketReadCredentials.
func WithTenantBucketCredentials(t tenantBucketCredentials) PlatformOption {
	return func(s *PlatformServer) { s.tenant = t }
}

var _ storagev1connect.StoragePlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer wires a PlatformServer.
func NewPlatformServer(ops systemBucketOps, opts ...PlatformOption) *PlatformServer {
	s := &PlatformServer{ops: ops, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requireService returns the bucket namespace of a trusted system service
// caller, denying every other caller: its verified service group, or its
// service name when it has no group (ADR-0092). A trusted caller with neither
// is refused: the namespace is what confines it to its own buckets.
func requireService(ctx context.Context) (string, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return "", err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return "", err
	}
	if c.ServiceGroup != "" {
		return c.ServiceGroup, nil
	}
	if c.ServiceName == "" {
		return "", connect.NewError(connect.CodePermissionDenied, errNoServiceName.Error()).WithCause(errNoServiceName)
	}
	return c.ServiceName, nil
}

// EnsureSystemBucket creates the caller's bucket for the purpose, idempotently.
func (s *PlatformServer) EnsureSystemBucket(ctx context.Context, req *storagev1.EnsureSystemBucketRequest) (*storagev1.EnsureSystemBucketResponse, error) {
	service, err := requireService(ctx)
	if err != nil {
		return nil, err
	}
	name, err := s.ops.Ensure(ctx, service, req.GetPurpose(), req.GetVersioningEnabled())
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	return &storagev1.EnsureSystemBucketResponse{BucketName: name}, nil
}

// GetSystemBucketCredentials issues credentials limited to the caller's own
// bucket for the purpose and the requested accesses.
func (s *PlatformServer) GetSystemBucketCredentials(ctx context.Context, req *storagev1.GetSystemBucketCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	service, err := requireService(ctx)
	if err != nil {
		return nil, err
	}
	accesses, err := dataAccesses(req.GetAccesses())
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	creds, err := s.ops.Credentials(ctx, service, req.GetPurpose(), req.GetPrefix(), accesses)
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
		ExpireTime:      timestamppb.New(creds.Expiration),
		PhysicalBucket:  creds.PhysicalBucket,
		S3Endpoint:      creds.S3Endpoint,
	}, nil
}

// ExpireSystemBucketPrefix schedules a prefix of the caller's own bucket for deletion.
func (s *PlatformServer) ExpireSystemBucketPrefix(ctx context.Context, req *storagev1.ExpireSystemBucketPrefixRequest) (*storagev1.ExpireSystemBucketPrefixResponse, error) {
	service, err := requireService(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.ops.ExpirePrefix(ctx, service, req.GetPurpose(), req.GetPrefix(), req.GetExpireAfterDays()); err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	return &storagev1.ExpireSystemBucketPrefixResponse{}, nil
}

// GetBucketReadCredentials issues read-only credentials limited to one tenant
// bucket, for platform automation that copies it off the cluster (OPS-03).
// ServiceBindingInterceptor restricts the callers to the platform-automation
// group; the handler additionally requires a trusted system service. Write and
// delete are never requested, whatever the caller asks.
func (s *PlatformServer) GetBucketReadCredentials(ctx context.Context, req *storagev1.GetBucketReadCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	service, err := requireService(ctx)
	if err != nil {
		return nil, err
	}
	if s.tenant == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "storage: tenant bucket read credentials are not enabled")
	}
	projectID, bucket := req.GetProjectId(), req.GetBucketName()
	if projectID == "" || bucket == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "storage: project_id and bucket_name are required")
	}
	creds, err := s.tenant.GetStorageCredentials(ctx, projectID, bucket, []DataAccess{DataAccessRead})
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	s.logger.InfoContext(ctx, "storage: issued read credentials for a tenant bucket", "caller_service", service, "project_id", projectID, "bucket", bucket)
	return &storagev1.GetStorageCredentialsResponse{
		AccessKeyId:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
		ExpireTime:      timestamppb.New(creds.Expiration),
		PhysicalBucket:  creds.PhysicalBucket,
		S3Endpoint:      creds.S3Endpoint,
	}, nil
}
