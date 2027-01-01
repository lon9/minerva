package storage_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/storage"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type waitBucketServer struct {
	storagev1.UnimplementedStorageServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitBucketServer) CreateBucket(context.Context, *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
	return &storagev1.Bucket{Name: "n", Status: s.status}, nil
}

func (s *waitBucketServer) GetBucket(context.Context, *storagev1.GetBucketRequest) (*storagev1.Bucket, error) {
	return &storagev1.Bucket{Name: "n", Status: s.status}, nil
}

func TestBucketsCreate_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { storagev1.RegisterStorageServiceServer(s, &waitBucketServer{status: status}) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(storage.NewCommand(f)), stdout, "buckets", "create", "--project", "11111111-1111-1111-1111-111111111111", "--name", "n", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
