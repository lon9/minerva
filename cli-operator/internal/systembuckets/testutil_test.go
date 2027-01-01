package systembuckets_test

import (
	"bytes"
	"context"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/systembuckets"
	"github.com/lon9/minerva/cli/pkg/clitest"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// fakeAdmin records requests and answers with canned responses.
type fakeAdmin struct {
	storagev1.UnimplementedStoragePlatformAdminServiceServer

	gotEnsure *storagev1.EnsureSystemBucketRequest
	gotCreds  *storagev1.GetSystemBucketCredentialsRequest
	gotExpire *storagev1.ExpireSystemBucketPrefixRequest
}

func (f *fakeAdmin) EnsureSystemBucket(_ context.Context, r *storagev1.EnsureSystemBucketRequest) (*storagev1.EnsureSystemBucketResponse, error) {
	f.gotEnsure = r
	return &storagev1.EnsureSystemBucketResponse{BucketName: "sys-registry-" + r.GetPurpose()}, nil
}

func (f *fakeAdmin) GetSystemBucketCredentials(_ context.Context, r *storagev1.GetSystemBucketCredentialsRequest) (*storagev1.GetStorageCredentialsResponse, error) {
	f.gotCreds = r
	return &storagev1.GetStorageCredentialsResponse{AccessKeyId: "AKIAEXAMPLE", SecretAccessKey: "s3cr3t-value", PhysicalBucket: "sys-registry-blobs"}, nil
}

func (f *fakeAdmin) ExpireSystemBucketPrefix(_ context.Context, r *storagev1.ExpireSystemBucketPrefixRequest) (*storagev1.ExpireSystemBucketPrefixResponse, error) {
	f.gotExpire = r
	return &storagev1.ExpireSystemBucketPrefixResponse{}, nil
}

func newTestFactory(t *testing.T, admin storagev1.StoragePlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		storagev1.RegisterStoragePlatformAdminServiceServer(srv, admin)
	})
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, optest.NewRootCmd(systembuckets.NewCommand(f)), stdout, args...)
}
