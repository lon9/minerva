package seaweedfs_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
)

// TestSystemBucketService_IsolatesServicesOnRealSeaweedFS is the isolation
// boundary of ADR-0092 end to end: a service's credentials reach only its own
// system bucket, never another service's (even one whose name is a prefix
// extension of it) and never a tenant bucket.
func TestSystemBucketService_IsolatesServicesOnRealSeaweedFS(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	ctx := context.Background()
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: endpoint, AccessKey: stsAdminAccessKey, SecretKey: stsAdminSecretKey})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	svc := storage.NewSystemBucketService(backend, newSTSIssuer(t, endpoint, stsRoleARN))
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})

	own, err := svc.Ensure(ctx, "build", "logs", false)
	if err != nil {
		t.Fatalf("Ensure own: %v", err)
	}
	other, err := svc.Ensure(ctx, "build-logs", "x", false)
	if err != nil {
		t.Fatalf("Ensure other service: %v", err)
	}
	if _, err := admin.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String(bucketA)})); err != nil {
		t.Fatalf("create tenant bucket: %v", err)
	}
	for _, bucket := range []string{other, bucketA} {
		if _, err := admin.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String("obj"), Body: bytes.NewReader([]byte("data"))})); err != nil {
			t.Fatalf("seed %s: %v", bucket, err)
		}
	}

	creds, err := svc.Credentials(ctx, "build", "logs", "", []storage.DataAccess{storage.DataAccessRead, storage.DataAccessWrite})
	if err != nil {
		t.Fatalf("Credentials: %v", err)
	}
	c := clientWith(endpoint, creds)

	tests := map[string]struct {
		act    func() error
		wantOK bool
	}{
		"writes its own bucket": {
			act: func() error {
				_, err := c.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(own), Key: aws.String("k"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
			wantOK: true,
		},
		"reads its own bucket": {
			act: func() error {
				_, err := c.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(own)})
				return err
			},
			wantOK: true,
		},
		"cannot read another service's system bucket": {
			act: func() error {
				_, err := c.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: aws.String(other), Key: aws.String("obj")}))
				return err
			},
		},
		"cannot write another service's system bucket": {
			act: func() error {
				_, err := c.PutObject(connecttest.WithRequest(t, ctx, &s3.PutObjectInput{Bucket: aws.String(other), Key: aws.String("k"), Body: bytes.NewReader([]byte("x"))}))
				return err
			},
		},
		"cannot read a tenant bucket": {
			act: func() error {
				_, err := c.GetObject(connecttest.WithRequest(t, ctx, &s3.GetObjectInput{Bucket: aws.String(bucketA), Key: aws.String("obj")}))
				return err
			},
		},
		"cannot delete from its own bucket without the delete grant": {
			act: func() error {
				_, err := c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(own), Key: aws.String("k")})
				return err
			},
		},
		"cannot create buckets": {
			act: func() error {
				_, err := c.CreateBucket(connecttest.WithRequest(t, ctx, &s3.CreateBucketInput{Bucket: aws.String("sys-build-other")}))
				return err
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			err := tc.act()

			// Assert
			if tc.wantOK && err != nil {
				t.Fatalf("operation denied, want allowed: %v", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatal("operation allowed, want denied")
			}
		})
	}
}

func TestSystemBucketService_EnsureIsIdempotentAndEnablesVersioningOnRealSeaweedFS(t *testing.T) {
	// Arrange
	endpoint := newSTSSeaweedFS(t)
	ctx := context.Background()
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{Endpoint: endpoint, AccessKey: stsAdminAccessKey, SecretKey: stsAdminSecretKey})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	svc := storage.NewSystemBucketService(backend, nil)

	// Act: the second call finds the bucket already there.
	first, err := svc.Ensure(ctx, "audit-writer", "archive", true)
	if err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	second, err := svc.Ensure(ctx, "audit-writer", "archive", true)
	if err != nil {
		t.Fatalf("second Ensure: %v", err)
	}

	// Assert
	if first != second {
		t.Fatalf("names differ: %q vs %q", first, second)
	}
	admin := clientWith(endpoint, storage.Credentials{AccessKeyID: stsAdminAccessKey, SecretAccessKey: stsAdminSecretKey})
	got, err := admin.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String(first)})
	if err != nil {
		t.Fatalf("GetBucketVersioning: %v", err)
	}
	if got.Status != s3types.BucketVersioningStatusEnabled {
		t.Fatalf("versioning = %q, want Enabled", got.Status)
	}
}
