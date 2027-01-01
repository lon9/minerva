package audit

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/svcoperator"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// storageBucketReaderRole is the read-only predefined role (storage.buckets.read
// only) Audit Log Service grants its service group to confirm an archive bucket
// exists (ADR-0098); the data plane stays out of reach.
const storageBucketReaderRole = "storage.buckets.reader"

// BucketGetter is the subset of storagev1.StorageServiceClient the verifier
// needs.
type BucketGetter interface {
	GetBucket(ctx context.Context, in *storagev1.GetBucketRequest, opts ...grpc.CallOption) (*storagev1.Bucket, error)
}

// StorageBucketVerifier is the BucketVerifier backed by Storage Service. It
// asks Storage as Audit Log Service itself, so the answer reflects what the
// archive job will be able to reach, not what the requesting tenant can.
type StorageBucketVerifier struct {
	granter svcoperator.ServiceGroupRoleGranter
	buckets BucketGetter
}

var _ BucketVerifier = (*StorageBucketVerifier)(nil)

// NewStorageBucketVerifier returns a verifier that uses granter to obtain
// storage.buckets.read and buckets to read the bucket.
func NewStorageBucketVerifier(granter svcoperator.ServiceGroupRoleGranter, buckets BucketGetter) *StorageBucketVerifier {
	return &StorageBucketVerifier{granter: granter, buckets: buckets}
}

// VerifyBucket grants the reader role (idempotent: AlreadyExists is success),
// then reads bucket. A missing bucket, or one pending deletion, is
// ErrArchiveBucketNotFound; FailedPrecondition from Storage (the project has
// not enabled the service) is ErrStorageNotEnabled. Anything else is returned
// wrapped and unclassified, so the caller reports "could not verify". The
// returned status says whether the bucket keeps earlier object versions.
func (v *StorageBucketVerifier) VerifyBucket(ctx context.Context, projectID, bucket string) (BucketStatus, error) {
	if _, err := v.granter.GrantRoleToServiceGroup(ctx, &iamv1.GrantRoleToServiceGroupRequest{ProjectId: projectID, RoleName: storageBucketReaderRole}); err != nil && status.Code(err) != codes.AlreadyExists {
		return BucketStatus{}, fmt.Errorf("audit: grant storage bucket reader role for project %s: %w", projectID, err)
	}
	b, err := v.buckets.GetBucket(ctx, &storagev1.GetBucketRequest{ProjectId: projectID, BucketName: bucket})
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound:
		return BucketStatus{}, ErrArchiveBucketNotFound
	case codes.FailedPrecondition:
		return BucketStatus{}, ErrStorageNotEnabled
	default:
		return BucketStatus{}, fmt.Errorf("audit: get bucket %s in project %s: %w", bucket, projectID, err)
	}
	if b.GetDeleteRequestTime() != nil {
		return BucketStatus{}, ErrArchiveBucketNotFound
	}
	return BucketStatus{VersioningEnabled: b.GetVersioningEnabled()}, nil
}
