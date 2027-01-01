package storageplatform_test

import (
	"context"
	"testing"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type mockServer struct {
	storagev1.UnimplementedStoragePlatformAdminServiceServer
	ensureBucket func(*storagev1.EnsureSystemBucketRequest) (*storagev1.EnsureSystemBucketResponse, error)
	getCreds     func(*storagev1.GetSystemBucketCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error)
	expire       func(*storagev1.ExpireSystemBucketPrefixRequest) (*storagev1.ExpireSystemBucketPrefixResponse, error)
	bucketCreds  func(*storagev1.GetBucketReadCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error)
}

func (m *mockServer) GetBucketReadCredentials(_ context.Context, r *storagev1.GetBucketReadCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	return m.bucketCreds(r)
}

func (m *mockServer) EnsureSystemBucket(_ context.Context, r *storagev1.EnsureSystemBucketRequest) (*storagev1.EnsureSystemBucketResponse, error) {
	return m.ensureBucket(r)
}
func (m *mockServer) GetSystemBucketCredentials(_ context.Context, r *storagev1.GetSystemBucketCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	return m.getCreds(r)
}
func (m *mockServer) ExpireSystemBucketPrefix(_ context.Context, r *storagev1.ExpireSystemBucketPrefixRequest) (*storagev1.ExpireSystemBucketPrefixResponse, error) {
	return m.expire(r)
}

func TestEnsureSystemBucket_SendsPurposeAndVersioningAndReturnsName(t *testing.T) {
	// Arrange
	var got *storagev1.EnsureSystemBucketRequest
	client := newTestClient(t, &mockServer{
		ensureBucket: func(r *storagev1.EnsureSystemBucketRequest) (*storagev1.EnsureSystemBucketResponse, error) {
			got = r
			return &storagev1.EnsureSystemBucketResponse{BucketName: "sys-registry-blobs"}, nil
		},
	})

	// Act
	name, err := client.EnsureSystemBucket(context.Background(), "blobs", true)

	// Assert
	if err != nil {
		t.Fatalf("EnsureSystemBucket: %v", err)
	}
	if got.GetPurpose() != "blobs" || !got.GetVersioningEnabled() {
		t.Fatalf("request = %v", got)
	}
	if name != "sys-registry-blobs" {
		t.Fatalf("bucket name = %q", name)
	}
}

func TestGetSystemBucketCredentials_SendsPurposeAndAccessesAndReturnsCredentials(t *testing.T) {
	// Arrange
	var got *storagev1.GetSystemBucketCredentialsRequest
	client := newTestClient(t, &mockServer{
		getCreds: func(r *storagev1.GetSystemBucketCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
			got = r
			return &storagev1.GetStorageCredentialsResponse{AccessKeyId: "AKIA", PhysicalBucket: "sys-registry-blobs"}, nil
		},
	})

	// Act
	creds, err := client.GetSystemBucketCredentials(context.Background(), "blobs", storagev1.DataAccess_DATA_ACCESS_READ)

	// Assert
	if err != nil {
		t.Fatalf("GetSystemBucketCredentials: %v", err)
	}
	if got.GetPurpose() != "blobs" || len(got.GetAccesses()) != 1 || got.GetAccesses()[0] != storagev1.DataAccess_DATA_ACCESS_READ {
		t.Fatalf("request = %v", got)
	}
	if creds.GetAccessKeyId() != "AKIA" || creds.GetPhysicalBucket() != "sys-registry-blobs" {
		t.Fatalf("credentials = %v", creds)
	}
}

func TestExpireSystemBucketPrefix_SendsEveryField(t *testing.T) {
	// Arrange
	var got *storagev1.ExpireSystemBucketPrefixRequest
	client := newTestClient(t, &mockServer{
		expire: func(r *storagev1.ExpireSystemBucketPrefixRequest) (*storagev1.ExpireSystemBucketPrefixResponse, error) {
			got = r
			return &storagev1.ExpireSystemBucketPrefixResponse{}, nil
		},
	})

	// Act
	err := client.ExpireSystemBucketPrefix(context.Background(), "backups", "db-1/", 7)

	// Assert
	if err != nil {
		t.Fatalf("ExpireSystemBucketPrefix: %v", err)
	}
	if got.GetPurpose() != "backups" || got.GetPrefix() != "db-1/" || got.GetExpireAfterDays() != 7 {
		t.Fatalf("request = %v", got)
	}
}

func TestGetBucketReadCredentials_SendsProjectAndBucket(t *testing.T) {
	// Arrange
	var got *storagev1.GetBucketReadCredentialsRequest
	client := newTestClient(t, &mockServer{
		bucketCreds: func(r *storagev1.GetBucketReadCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
			got = r
			return &storagev1.GetStorageCredentialsResponse{AccessKeyId: "AKIA", PhysicalBucket: "bkt-1"}, nil
		},
	})

	// Act
	creds, err := client.GetBucketReadCredentials(context.Background(), "p1", "archive")

	// Assert
	if err != nil {
		t.Fatalf("GetBucketReadCredentials: %v", err)
	}
	if got.GetProjectId() != "p1" || got.GetBucketName() != "archive" {
		t.Fatalf("request = %v", got)
	}
	if creds.GetAccessKeyId() != "AKIA" || creds.GetPhysicalBucket() != "bkt-1" {
		t.Fatalf("credentials = %v", creds)
	}
}
