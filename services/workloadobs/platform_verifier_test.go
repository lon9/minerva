package workloadobs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/services/workloadobs"
)

type fakeAppPlatform struct {
	got    *applicationv1.VerifyApplicationOwnershipRequest
	gotJob *applicationv1.VerifyJobOwnershipRequest
	err    error
}

func (f *fakeAppPlatform) VerifyApplicationOwnership(_ context.Context, in *applicationv1.VerifyApplicationOwnershipRequest, _ ...grpc.CallOption) (*applicationv1.VerifyApplicationOwnershipResponse, error) {
	f.got = in
	return &applicationv1.VerifyApplicationOwnershipResponse{ClusterId: "c1"}, f.err
}

func (f *fakeAppPlatform) VerifyJobOwnership(_ context.Context, in *applicationv1.VerifyJobOwnershipRequest, _ ...grpc.CallOption) (*applicationv1.VerifyJobOwnershipResponse, error) {
	f.gotJob = in
	return &applicationv1.VerifyJobOwnershipResponse{ClusterId: "c1"}, f.err
}

type fakeFnPlatform struct {
	got *functionv1.VerifyFunctionOwnershipRequest
	err error
}

func (f *fakeFnPlatform) VerifyFunctionOwnership(_ context.Context, in *functionv1.VerifyFunctionOwnershipRequest, _ ...grpc.CallOption) (*functionv1.VerifyFunctionOwnershipResponse, error) {
	f.got = in
	return &functionv1.VerifyFunctionOwnershipResponse{}, f.err
}

func TestPlatformVerifier_routesByKindAndMapsNotFound(t *testing.T) {
	tests := []struct {
		name    string
		kind    workloadobsv1.WorkloadKind
		appErr  error
		fnErr   error
		wantErr error
		wantApp bool
	}{
		{"application exists", workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION, nil, nil, nil, true},
		{"application missing", workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION, status.Error(codes.NotFound, "x"), nil, workloadobs.ErrWorkloadNotFound, true},
		{"function missing", workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION, nil, status.Error(codes.NotFound, "x"), workloadobs.ErrWorkloadNotFound, false},
		{"function exists", workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION, nil, nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			app, fn := &fakeAppPlatform{err: tt.appErr}, &fakeFnPlatform{err: tt.fnErr}
			v := workloadobs.NewPlatformVerifier(app, fn)

			// Act
			err := v.VerifyWorkload(context.Background(), "p", "e", tt.kind, "w")

			// Assert
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
			require.Equal(t, tt.wantApp, app.got != nil)
			require.Equal(t, !tt.wantApp, fn.got != nil)
		})
	}
}

func TestPlatformVerifier_anOutageIsNotNotFound(t *testing.T) {
	// Arrange
	v := workloadobs.NewPlatformVerifier(&fakeAppPlatform{err: status.Error(codes.Unavailable, "down")}, &fakeFnPlatform{})

	// Act
	err := v.VerifyWorkload(context.Background(), "p", "e", workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION, "w")

	// Assert
	require.Error(t, err)
	require.False(t, errors.Is(err, workloadobs.ErrWorkloadNotFound))
}

func TestPlatformVerifier_asksTheApplicationServiceAboutAJob(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantErr error
	}{
		{"job exists", nil, nil},
		{"job missing", status.Error(codes.NotFound, "x"), workloadobs.ErrWorkloadNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			app, fn := &fakeAppPlatform{err: tt.err}, &fakeFnPlatform{}
			v := workloadobs.NewPlatformVerifier(app, fn)

			// Act
			err := v.VerifyWorkload(context.Background(), "p", "e", workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB, "j")

			// Assert
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
			require.NotNil(t, app.gotJob)
			require.Equal(t, "j", app.gotJob.JobId)
			require.Nil(t, app.got)
			require.Nil(t, fn.got)
		})
	}
}
