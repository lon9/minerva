package storage_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/storage"
)

func updateBucketReq(resource *storagev1.Bucket, paths ...string) *storagev1.UpdateBucketRequest {
	return withCaller(&storagev1.UpdateBucketRequest{
		ProjectId: testProject, BucketName: "assets", Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	})
}

func labeledBucket() *paasv1beta1.Bucket {
	b := existingBucket("assets", testProject)
	b.Labels[managedlabel.Key] = "stack-a"
	return b
}

func TestServer_UpdateBucket_PassesTheLabelsAndTranslatesTheResponse(t *testing.T) {
	ops := &fakeBucketOps{b: labeledBucket()}
	s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.UpdateBucket(connecttest.WithRequest(t, context.Background(), updateBucketReq(&storagev1.Bucket{Labels: managedByStackA}, "labels")))

	require.NoError(t, err)
	require.Equal(t, managedByStackA, ops.gotLabels)
	require.Equal(t, testProject, ops.gotProject)
	require.Equal(t, "assets", ops.gotName)
	require.Equal(t, managedByStackA, resp.GetLabels())
}

func TestServer_UpdateBucket_RejectsAMaskThatIsNotJustLabels(t *testing.T) {
	for name, paths := range map[string][]string{
		"empty":       nil,
		"other path":  {"environment_ref"},
		"with labels": {"labels", "environment_ref"},
		"wildcard":    {"*"},
	} {
		t.Run(name, func(t *testing.T) {
			ops := &fakeBucketOps{b: labeledBucket()}
			s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			_, err := s.UpdateBucket(connecttest.WithRequest(t, context.Background(), updateBucketReq(&storagev1.Bucket{Labels: managedByStackA}, paths...)))

			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, ops.calls)
		})
	}
}

func TestServer_UpdateBucket_AnEmptyResourceClearsTheLabels(t *testing.T) {
	ops := &fakeBucketOps{b: existingBucket("assets", testProject)}
	s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.UpdateBucket(connecttest.WithRequest(t, context.Background(), updateBucketReq(nil, "labels")))

	require.NoError(t, err)
	require.Empty(t, ops.gotLabels)
	require.Equal(t, 1, ops.calls)
}

func TestServer_CreateBucket_PassesTheLabelsToTheService(t *testing.T) {
	ops := &fakeBucketOps{b: labeledBucket()}
	s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.CreateBucket(connecttest.WithRequest(t, context.Background(), withCaller(&storagev1.CreateBucketRequest{
		ProjectId: testProject, Name: "assets", Labels: managedByStackA,
	})))

	require.NoError(t, err)
	require.Equal(t, managedByStackA, ops.gotLabels)
}

func TestServer_UpdateBucket_PassesTheRequestEtagAndMapsItsRefusals(t *testing.T) {
	ops := &fakeBucketOps{b: labeledBucket()}
	s := storage.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.UpdateBucket(connecttest.WithRequest(t, context.Background(), updateBucketReq(&storagev1.Bucket{Etag: "read-etag"}, "labels")))

	require.NoError(t, err)
	require.Equal(t, "read-etag", ops.gotEtag)
	require.Equal(t, storage.BucketETag(labeledBucket()), resp.GetEtag())
	for refusal, code := range map[error]connect.Code{etag.ErrRequired: connect.CodeInvalidArgument, etag.ErrMismatch: connect.CodeAborted} {
		ops.err = refusal
		_, err := s.UpdateBucket(connecttest.WithRequest(t, context.Background(), updateBucketReq(&storagev1.Bucket{}, "labels")))
		require.Equal(t, code, connect.CodeOf(err), "refusal %v", refusal)
	}
}
