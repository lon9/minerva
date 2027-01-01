package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeApplicationPlatformClient struct {
	err       error
	clusterID string
	got       *applicationv1.VerifyApplicationOwnershipRequest
	gotJob    *applicationv1.VerifyJobOwnershipRequest
}

func (f *fakeApplicationPlatformClient) VerifyJobOwnership(_ context.Context, in *applicationv1.VerifyJobOwnershipRequest, _ ...grpc.CallOption) (*applicationv1.VerifyJobOwnershipResponse, error) {
	f.gotJob = in
	if f.err != nil {
		return nil, f.err
	}
	return &applicationv1.VerifyJobOwnershipResponse{ClusterId: f.clusterID}, nil
}

func (f *fakeApplicationPlatformClient) VerifyApplicationOwnership(_ context.Context, in *applicationv1.VerifyApplicationOwnershipRequest, _ ...grpc.CallOption) (*applicationv1.VerifyApplicationOwnershipResponse, error) {
	f.got = in
	if f.err != nil {
		return nil, f.err
	}
	return &applicationv1.VerifyApplicationOwnershipResponse{ClusterId: f.clusterID}, nil
}

func TestApplicationOwnershipClient_ForwardsIDsAndSucceeds(t *testing.T) {
	// Arrange
	fake := &fakeApplicationPlatformClient{clusterID: "west"}
	c := admin.NewApplicationOwnershipClient(fake)

	// Act
	clusterID, err := c.VerifyApplicationOwnership(context.Background(), "proj-1", "env-1", "app-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", clusterID)
	require.Equal(t, "proj-1", fake.got.GetProjectId())
	require.Equal(t, "env-1", fake.got.GetEnvironmentId())
	require.Equal(t, "app-1", fake.got.GetApplicationId())
}

func TestApplicationOwnershipClient_MapsNotFoundAndInvalidArgumentToNotOwned(t *testing.T) {
	for _, code := range []codes.Code{codes.NotFound, codes.InvalidArgument} {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange
			c := admin.NewApplicationOwnershipClient(&fakeApplicationPlatformClient{err: status.Error(code, "no")})

			// Act
			_, err := c.VerifyApplicationOwnership(context.Background(), "proj-1", "env-1", "app-1")

			// Assert
			require.ErrorIs(t, err, admin.ErrApplicationNotOwned)
		})
	}
}

func TestApplicationOwnershipClient_KeepsOtherFailuresDistinctFromNotOwned(t *testing.T) {
	// An outage must never look like "not owned" nor like success.
	for name, cause := range map[string]error{
		"unavailable": status.Error(codes.Unavailable, "down"),
		"permission":  status.Error(codes.PermissionDenied, "not trusted"),
		"non-status":  errors.New("dial failed"),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := admin.NewApplicationOwnershipClient(&fakeApplicationPlatformClient{err: cause})

			// Act
			_, err := c.VerifyApplicationOwnership(context.Background(), "proj-1", "env-1", "app-1")

			// Assert
			require.Error(t, err)
			require.NotErrorIs(t, err, admin.ErrApplicationNotOwned)
		})
	}
}

func TestApplicationOwnershipClient_FailsClosedWhenTheResponseHasNoCluster(t *testing.T) {
	// Arrange: an Application Service that does not report a cluster must not
	// let IAM guess an issuer.
	c := admin.NewApplicationOwnershipClient(&fakeApplicationPlatformClient{})

	// Act
	_, err := c.VerifyApplicationOwnership(context.Background(), "proj-1", "env-1", "app-1")

	// Assert
	require.Error(t, err)
	require.NotErrorIs(t, err, admin.ErrApplicationNotOwned)
}

func TestApplicationOwnershipClient_VerifyJobOwnership_ForwardsIDsAndSucceeds(t *testing.T) {
	// Arrange
	fake := &fakeApplicationPlatformClient{clusterID: "west"}
	c := admin.NewApplicationOwnershipClient(fake)

	// Act
	clusterID, err := c.VerifyJobOwnership(context.Background(), "proj-1", "env-1", "job-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", clusterID)
	require.Equal(t, "proj-1", fake.gotJob.GetProjectId())
	require.Equal(t, "env-1", fake.gotJob.GetEnvironmentId())
	require.Equal(t, "job-1", fake.gotJob.GetJobId())
	require.Nil(t, fake.got, "a Job check must not ask about an Application")
}

func TestApplicationOwnershipClient_VerifyJobOwnership_MapsNotFoundAndInvalidArgumentToNotOwned(t *testing.T) {
	for _, code := range []codes.Code{codes.NotFound, codes.InvalidArgument} {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange
			c := admin.NewApplicationOwnershipClient(&fakeApplicationPlatformClient{err: status.Error(code, "no")})

			// Act
			_, err := c.VerifyJobOwnership(context.Background(), "proj-1", "env-1", "job-1")

			// Assert
			require.ErrorIs(t, err, admin.ErrJobNotOwned)
		})
	}
}

func TestApplicationOwnershipClient_VerifyJobOwnership_KeepsOtherFailuresDistinctFromNotOwned(t *testing.T) {
	// An outage must never look like "not owned" nor like success.
	for name, cause := range map[string]error{
		"unavailable":         status.Error(codes.Unavailable, "down"),
		"permission":          status.Error(codes.PermissionDenied, "not trusted"),
		"failed precondition": status.Error(codes.FailedPrecondition, "job ownership is not configured"),
		"non-status":          errors.New("dial failed"),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := admin.NewApplicationOwnershipClient(&fakeApplicationPlatformClient{err: cause})

			// Act
			_, err := c.VerifyJobOwnership(context.Background(), "proj-1", "env-1", "job-1")

			// Assert
			require.Error(t, err)
			require.NotErrorIs(t, err, admin.ErrJobNotOwned)
		})
	}
}

func TestApplicationOwnershipClient_VerifyJobOwnership_FailsClosedWhenTheResponseHasNoCluster(t *testing.T) {
	// Arrange: an Application Service that does not report a cluster must not
	// let IAM guess an issuer.
	c := admin.NewApplicationOwnershipClient(&fakeApplicationPlatformClient{})

	// Act
	_, err := c.VerifyJobOwnership(context.Background(), "proj-1", "env-1", "job-1")

	// Assert
	require.Error(t, err)
	require.NotErrorIs(t, err, admin.ErrJobNotOwned)
}
