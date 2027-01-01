package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/storage"
)

type fakeTenantCredentials struct {
	project, bucket string
	accesses        []storage.DataAccess
	calls           int
	err             error
	s3Endpoint      string
}

func (f *fakeTenantCredentials) GetStorageCredentials(_ context.Context, projectID, bucketName string, accesses []storage.DataAccess) (storage.Credentials, error) {
	f.calls++
	f.project, f.bucket, f.accesses = projectID, bucketName, accesses
	if f.err != nil {
		return storage.Credentials{}, f.err
	}
	return storage.Credentials{
		AccessKeyID: "AK", SecretAccessKey: "SK", SessionToken: "ST",
		Expiration: time.Unix(1_700_000_000, 0), PhysicalBucket: "bkt-uid-1", S3Endpoint: f.s3Endpoint,
	}, nil
}

func newReadCredentialsServer(creds *fakeTenantCredentials) *storage.PlatformServer {
	return storage.NewPlatformServer(&fakeSystemBuckets{}, storage.WithTenantBucketCredentials(creds))
}

func TestPlatformServer_GetBucketReadCredentials_IssuesReadOnlyCredentialsForOneBucket(t *testing.T) {
	// Arrange
	creds := &fakeTenantCredentials{}
	srv := newReadCredentialsServer(creds)

	// Act
	resp, err := srv.GetBucketReadCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetBucketReadCredentialsRequest{ProjectId: "p-1", BucketName: "audit-a"}, "backup-replicator", true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "bkt-uid-1", resp.GetPhysicalBucket())
	require.Equal(t, "AK", resp.GetAccessKeyId())
	require.Equal(t, "p-1", creds.project)
	require.Equal(t, "audit-a", creds.bucket)
	require.Equal(t, []storage.DataAccess{storage.DataAccessRead}, creds.accesses, "never write or delete")
}

func TestPlatformServer_GetBucketReadCredentials_ReturnsTheConfiguredS3Endpoint(t *testing.T) {
	// Arrange: the bucket's cell decides the endpoint, so a caller must not rely on its own fixed value.
	srv := storage.NewPlatformServer(&fakeSystemBuckets{},
		storage.WithTenantBucketCredentials(&fakeTenantCredentials{s3Endpoint: "https://s3.example.test"}))

	// Act
	resp, err := srv.GetBucketReadCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetBucketReadCredentialsRequest{ProjectId: "p-1", BucketName: "audit-a"}, "backup-replicator", true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://s3.example.test", resp.GetS3Endpoint())
}

func TestPlatformServer_GetBucketReadCredentials_RejectsAnUntrustedCaller(t *testing.T) {
	creds := &fakeTenantCredentials{}
	srv := newReadCredentialsServer(creds)

	_, err := srv.GetBucketReadCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetBucketReadCredentialsRequest{ProjectId: "p-1", BucketName: "audit-a"}, "backup-replicator", false)))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, creds.calls)
}

func TestPlatformServer_GetBucketReadCredentials_RequiresProjectAndBucket(t *testing.T) {
	for name, msg := range map[string]*storagev1.GetBucketReadCredentialsRequest{
		"no project": {BucketName: "audit-a"},
		"no bucket":  {ProjectId: "p-1"},
	} {
		t.Run(name, func(t *testing.T) {
			creds := &fakeTenantCredentials{}
			srv := newReadCredentialsServer(creds)

			_, err := srv.GetBucketReadCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(msg, "backup-replicator", true)))

			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, creds.calls)
		})
	}
}

func TestPlatformServer_GetBucketReadCredentials_MapsABucketThatIsNotThere(t *testing.T) {
	srv := newReadCredentialsServer(&fakeTenantCredentials{err: storage.ErrBucketNotFound})

	_, err := srv.GetBucketReadCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetBucketReadCredentialsRequest{ProjectId: "p-1", BucketName: "gone"}, "backup-replicator", true)))

	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestPlatformServer_GetBucketReadCredentials_IsUnimplementedWithoutTenantCredentials(t *testing.T) {
	srv := storage.NewPlatformServer(&fakeSystemBuckets{})

	_, err := srv.GetBucketReadCredentials(connecttest.WithRequest(t, context.Background(), serviceRequest(&storagev1.GetBucketReadCredentialsRequest{ProjectId: "p-1", BucketName: "audit-a"}, "backup-replicator", true)))

	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}
