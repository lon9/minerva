package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakeBucketReaderGranter struct {
	err   error
	calls []string
	roles []string
}

func (f *fakeBucketReaderGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.calls = append(f.calls, in.GetProjectId())
	f.roles = append(f.roles, in.GetRoleName())
	return &iamv1.RoleBinding{}, f.err
}

type fakeBucketGetter struct {
	bucket *storagev1.Bucket
	err    error
	calls  []*storagev1.GetBucketRequest
}

func (f *fakeBucketGetter) GetBucket(_ context.Context, in *storagev1.GetBucketRequest, _ ...grpc.CallOption) (*storagev1.Bucket, error) {
	f.calls = append(f.calls, in)
	return f.bucket, f.err
}

func TestStorageBucketVerifier_GrantsReaderRoleThenReadsTheBucketInTheSameProject(t *testing.T) {
	// Arrange
	granter := &fakeBucketReaderGranter{}
	getter := &fakeBucketGetter{bucket: &storagev1.Bucket{Name: "archive"}}
	v := NewStorageBucketVerifier(granter, getter)

	// Act
	_, err := v.VerifyBucket(context.Background(), "proj-1", "archive")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"proj-1"}, granter.calls)
	require.Equal(t, []string{"storage.buckets.reader"}, granter.roles)
	require.Len(t, getter.calls, 1)
	require.Equal(t, "proj-1", getter.calls[0].GetProjectId())
	require.Equal(t, "archive", getter.calls[0].GetBucketName())
}

func TestStorageBucketVerifier_TreatsAnExistingRoleBindingAsSuccess(t *testing.T) {
	// Arrange
	granter := &fakeBucketReaderGranter{err: status.Error(codes.AlreadyExists, "exists")}
	v := NewStorageBucketVerifier(granter, &fakeBucketGetter{bucket: &storagev1.Bucket{}})

	// Act
	_, err := v.VerifyBucket(context.Background(), "proj-1", "archive")

	// Assert
	require.NoError(t, err)
}

func TestStorageBucketVerifier_MapsStorageAnswers(t *testing.T) {
	tests := []struct {
		name    string
		bucket  *storagev1.Bucket
		getErr  error
		wantErr error
	}{
		{"bucket not found", nil, status.Error(codes.NotFound, "no"), ErrArchiveBucketNotFound},
		{"storage not enabled", nil, status.Error(codes.FailedPrecondition, "not enabled"), ErrStorageNotEnabled},
		{"bucket pending deletion", &storagev1.Bucket{DeleteRequestTime: timestamppb.Now()}, nil, ErrArchiveBucketNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			v := NewStorageBucketVerifier(&fakeBucketReaderGranter{}, &fakeBucketGetter{bucket: tc.bucket, err: tc.getErr})

			// Act
			_, err := v.VerifyBucket(context.Background(), "proj-1", "archive")

			// Assert
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestStorageBucketVerifier_ReturnsAnUnclassifiedErrorWhenStorageCannotBeAsked(t *testing.T) {
	tests := []struct {
		name    string
		grant   error
		getErr  error
		wantGet int
	}{
		{"grant fails", errors.New("iam down"), nil, 0},
		{"get fails", nil, status.Error(codes.Unavailable, "down"), 1},
		{"permission denied", nil, status.Error(codes.PermissionDenied, "no"), 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			getter := &fakeBucketGetter{bucket: &storagev1.Bucket{}, err: tc.getErr}
			v := NewStorageBucketVerifier(&fakeBucketReaderGranter{err: tc.grant}, getter)

			// Act
			_, err := v.VerifyBucket(context.Background(), "proj-1", "archive")

			// Assert
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrArchiveBucketNotFound)
			require.NotErrorIs(t, err, ErrStorageNotEnabled)
			require.Len(t, getter.calls, tc.wantGet)
		})
	}
}

func TestStorageBucketVerifier_ReportsWhetherTheBucketIsVersioned(t *testing.T) {
	for _, versioned := range []bool{true, false} {
		// Arrange
		v := NewStorageBucketVerifier(&fakeBucketReaderGranter{}, &fakeBucketGetter{bucket: &storagev1.Bucket{VersioningEnabled: versioned}})

		// Act
		got, err := v.VerifyBucket(context.Background(), "proj-1", "archive")

		// Assert
		require.NoError(t, err)
		require.Equal(t, versioned, got.VersioningEnabled)
	}
}
