package function_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/services/function"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeReserveQuotaClient struct {
	got *projectv1.ReserveQuotaRequest
	err error
}

func (f *fakeReserveQuotaClient) ReserveQuota(_ context.Context, in *projectv1.ReserveQuotaRequest, _ ...grpc.CallOption) (*projectv1.ReserveQuotaResponse, error) {
	f.got = in
	return &projectv1.ReserveQuotaResponse{}, f.err
}

func TestProjectQuotaReserver_ReservesFunctionUnitsOfTheProject(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{}

	// Act
	err := function.NewProjectQuotaReserver(c).ReserveFunctions(context.Background(), testProject, 1)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, c.got.GetProjectId())
	require.Equal(t, "function", c.got.GetKind())
	require.Equal(t, int32(1), c.got.GetDelta())
}

func TestProjectQuotaReserver_PassesANegativeDeltaToReturnUnits(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{}

	// Act
	err := function.NewProjectQuotaReserver(c).ReserveFunctions(context.Background(), testProject, -2)

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(-2), c.got.GetDelta())
}

func TestProjectQuotaReserver_MapsResourceExhaustedToErrQuotaExceeded(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{err: status.Error(codes.ResourceExhausted, "full")}

	// Act
	err := function.NewProjectQuotaReserver(c).ReserveFunctions(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, function.ErrQuotaExceeded)
}

func TestProjectQuotaReserver_MapsFailedPreconditionToErrProjectNotActive(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{err: status.Error(codes.FailedPrecondition, "invalid state")}

	// Act
	err := function.NewProjectQuotaReserver(c).ReserveFunctions(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, function.ErrProjectNotActive)
}

func TestProjectQuotaReserver_OtherErrorsPassThrough(t *testing.T) {
	// Arrange
	boom := errors.New("project service down")
	c := &fakeReserveQuotaClient{err: boom}

	// Act
	err := function.NewProjectQuotaReserver(c).ReserveFunctions(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, function.ErrQuotaExceeded)
}
