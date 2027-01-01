package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/services/database"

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

func TestProjectQuotaReserver_ReservesDatabaseUnitsOfTheProject(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{}

	// Act
	err := database.NewProjectQuotaReserver(c).ReserveDatabases(context.Background(), testProject, 1)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, c.got.GetProjectId())
	require.Equal(t, "database", c.got.GetKind())
	require.Equal(t, int32(1), c.got.GetDelta())
}

func TestProjectQuotaReserver_PassesANegativeDeltaToReturnUnits(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{}

	// Act
	err := database.NewProjectQuotaReserver(c).ReserveDatabases(context.Background(), testProject, -1)

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(-1), c.got.GetDelta())
}

func TestProjectQuotaReserver_MapsResourceExhaustedToErrQuotaExceeded(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{err: status.Error(codes.ResourceExhausted, "full")}

	// Act
	err := database.NewProjectQuotaReserver(c).ReserveDatabases(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, database.ErrQuotaExceeded)
}

func TestProjectQuotaReserver_MapsFailedPreconditionToErrProjectNotActive(t *testing.T) {
	// Arrange
	c := &fakeReserveQuotaClient{err: status.Error(codes.FailedPrecondition, "invalid state")}

	// Act
	err := database.NewProjectQuotaReserver(c).ReserveDatabases(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, database.ErrProjectNotActive)
}

func TestProjectQuotaReserver_OtherErrorsPassThrough(t *testing.T) {
	// Arrange
	boom := errors.New("project service down")
	c := &fakeReserveQuotaClient{err: boom}

	// Act
	err := database.NewProjectQuotaReserver(c).ReserveDatabases(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, database.ErrQuotaExceeded)
}
