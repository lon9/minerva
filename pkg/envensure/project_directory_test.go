package envensure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/envensure"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeProjectEnvironmentClient struct {
	resp *projectv1.Environment
	err  error
	got  *projectv1.GetEnvironmentRequest
}

func (f *fakeProjectEnvironmentClient) GetEnvironment(_ context.Context, in *projectv1.GetEnvironmentRequest, _ ...grpc.CallOption) (*projectv1.Environment, error) {
	f.got = in
	return f.resp, f.err
}

func TestProjectDirectory_GetEnvironment_ReturnsEnvironmentInfo(t *testing.T) {
	// Arrange
	c := &fakeProjectEnvironmentClient{resp: &projectv1.Environment{EnvironmentId: "env-1", ProjectId: "proj-1", Name: "Production", ClusterId: "cluster-a"}}
	dir := envensure.NewProjectDirectory(c)

	// Act
	info, err := dir.GetEnvironment(context.Background(), "proj-1", "env-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, envensure.Info{ID: "env-1", ProjectID: "proj-1", Name: "Production", ClusterID: "cluster-a"}, info)
	require.Equal(t, "proj-1", c.got.GetProjectId())
	require.Equal(t, "env-1", c.got.GetEnvironmentId())
}

func TestProjectDirectory_GetEnvironment_MapsNotFound(t *testing.T) {
	// Arrange
	dir := envensure.NewProjectDirectory(&fakeProjectEnvironmentClient{err: status.Error(codes.NotFound, "no such environment")})

	// Act
	_, err := dir.GetEnvironment(context.Background(), "proj-1", "env-1")

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestProjectDirectory_GetEnvironment_DoesNotMaskOtherFailuresAsNotFound(t *testing.T) {
	// Arrange: a permission problem (e.g. the environment-reader role was never
	// granted) or an outage must surface as itself, not as a missing environment.
	for _, code := range []codes.Code{codes.PermissionDenied, codes.Unavailable, codes.Internal} {
		t.Run(code.String(), func(t *testing.T) {
			dir := envensure.NewProjectDirectory(&fakeProjectEnvironmentClient{err: status.Error(code, "nope")})

			// Act
			_, err := dir.GetEnvironment(context.Background(), "proj-1", "env-1")

			// Assert
			require.Error(t, err)
			require.NotErrorIs(t, err, envensure.ErrEnvironmentNotFound)
		})
	}
}

func TestProjectDirectory_GetEnvironment_RejectsEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange: defence in depth, should Project Service ever answer for a different project.
	dir := envensure.NewProjectDirectory(&fakeProjectEnvironmentClient{resp: &projectv1.Environment{EnvironmentId: "env-1", ProjectId: "other"}})

	// Act
	_, err := dir.GetEnvironment(context.Background(), "proj-1", "env-1")

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestProjectDirectory_GetEnvironment_WrapsTransportError(t *testing.T) {
	dir := envensure.NewProjectDirectory(&fakeProjectEnvironmentClient{err: errors.New("dial tcp: refused")})

	_, err := dir.GetEnvironment(context.Background(), "proj-1", "env-1")

	require.ErrorContains(t, err, "refused")
}
