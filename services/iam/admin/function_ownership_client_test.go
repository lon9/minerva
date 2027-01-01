package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeFunctionPlatformClient struct {
	err       error
	clusterID string
	got       *functionv1.VerifyFunctionOwnershipRequest
}

func (f *fakeFunctionPlatformClient) VerifyFunctionOwnership(_ context.Context, in *functionv1.VerifyFunctionOwnershipRequest, _ ...grpc.CallOption) (*functionv1.VerifyFunctionOwnershipResponse, error) {
	f.got = in
	if f.err != nil {
		return nil, f.err
	}
	return &functionv1.VerifyFunctionOwnershipResponse{ClusterId: f.clusterID}, nil
}

func TestFunctionOwnershipClient_ForwardsIDsAndSucceeds(t *testing.T) {
	// Arrange
	fake := &fakeFunctionPlatformClient{clusterID: "west"}
	c := admin.NewFunctionOwnershipClient(fake)

	// Act
	clusterID, err := c.VerifyFunctionOwnership(context.Background(), "proj-1", "env-1", "fn-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", clusterID)
	require.Equal(t, "proj-1", fake.got.GetProjectId())
	require.Equal(t, "env-1", fake.got.GetEnvironmentId())
	require.Equal(t, "fn-1", fake.got.GetFunctionId())
}

func TestFunctionOwnershipClient_MapsNotFoundAndInvalidArgumentToNotOwned(t *testing.T) {
	for _, code := range []codes.Code{codes.NotFound, codes.InvalidArgument} {
		t.Run(code.String(), func(t *testing.T) {
			// Arrange
			c := admin.NewFunctionOwnershipClient(&fakeFunctionPlatformClient{err: status.Error(code, "no")})

			// Act
			_, err := c.VerifyFunctionOwnership(context.Background(), "proj-1", "env-1", "fn-1")

			// Assert
			require.ErrorIs(t, err, admin.ErrFunctionNotOwned)
		})
	}
}

func TestFunctionOwnershipClient_KeepsOtherFailuresDistinctFromNotOwned(t *testing.T) {
	// An outage must never look like "not owned" nor like success.
	for name, cause := range map[string]error{
		"unavailable": status.Error(codes.Unavailable, "down"),
		"permission":  status.Error(codes.PermissionDenied, "not trusted"),
		"non-status":  errors.New("dial failed"),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := admin.NewFunctionOwnershipClient(&fakeFunctionPlatformClient{err: cause})

			// Act
			_, err := c.VerifyFunctionOwnership(context.Background(), "proj-1", "env-1", "fn-1")

			// Assert
			require.Error(t, err)
			require.NotErrorIs(t, err, admin.ErrFunctionNotOwned)
		})
	}
}

func TestFunctionOwnershipClient_FailsClosedWhenTheResponseHasNoCluster(t *testing.T) {
	// Arrange: a Function Service that does not report a cluster must not let
	// IAM guess an issuer.
	c := admin.NewFunctionOwnershipClient(&fakeFunctionPlatformClient{})

	// Act
	_, err := c.VerifyFunctionOwnership(context.Background(), "proj-1", "env-1", "fn-1")

	// Assert
	require.Error(t, err)
	require.NotErrorIs(t, err, admin.ErrFunctionNotOwned)
}
