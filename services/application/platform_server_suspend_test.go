package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/envensure"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

type fakeEnvironmentSuspender struct {
	err error

	gotProject, gotEnvironment string
	gotSuspended               bool
	calls                      int
}

func (f *fakeEnvironmentSuspender) SetSuspended(_ context.Context, projectID, environmentID string, suspended bool) error {
	f.calls++
	f.gotProject, f.gotEnvironment, f.gotSuspended = projectID, environmentID, suspended
	return f.err
}

func suspendRequest(suspended bool) *applicationv1.SetEnvironmentSuspendedRequest {
	return &applicationv1.SetEnvironmentSuspendedRequest{ProjectId: "proj-1", EnvironmentId: "env-1", ClusterId: "default", Suspended: suspended}
}

func TestPlatformServer_SetEnvironmentSuspended_PassesTheFlagToTheEnvironment(t *testing.T) {
	for _, suspended := range []bool{true, false} {
		// Arrange
		f := &fakeEnvironmentSuspender{}
		s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentSuspend(f))

		// Act
		_, err := s.SetEnvironmentSuspended(connecttest.WithRequest(t, context.Background(), trustedRequest(suspendRequest(suspended))))

		// Assert
		require.NoError(t, err)
		require.Equal(t, 1, f.calls)
		require.Equal(t, "proj-1", f.gotProject)
		require.Equal(t, "env-1", f.gotEnvironment)
		require.Equal(t, suspended, f.gotSuspended)
	}
}

func TestPlatformServer_SetEnvironmentSuspended_MapsFailures(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want connect.Code
	}{
		{name: "a CRD of another Project is NOT_FOUND", err: envensure.ErrProjectMismatch, want: connect.CodeNotFound},
		{name: "a write failure is hidden behind INTERNAL", err: errors.New("apiserver down"), want: connect.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentSuspend(&fakeEnvironmentSuspender{err: tt.err}))

			// Act
			_, err := s.SetEnvironmentSuspended(connecttest.WithRequest(t, context.Background(), trustedRequest(suspendRequest(true))))

			// Assert
			require.Equal(t, tt.want, connect.CodeOf(err))
		})
	}
}

func TestPlatformServer_SetEnvironmentSuspended_RequiresATrustedSystemService(t *testing.T) {
	// Arrange
	f := &fakeEnvironmentSuspender{}
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentSuspend(f))

	// Act
	_, err := s.SetEnvironmentSuspended(connecttest.WithRequest(t, context.Background(), suspendRequest(true)))

	// Assert
	require.Error(t, err)
	require.Zero(t, f.calls)
}

func TestPlatformServer_SetEnvironmentSuspended_RequiresTheClusterFromTheCaller(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentSuspend(&fakeEnvironmentSuspender{}))
	req := suspendRequest(true)
	req.ClusterId = ""

	// Act
	_, err := s.SetEnvironmentSuspended(connecttest.WithRequest(t, context.Background(), trustedRequest(req)))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestPlatformServer_SetEnvironmentSuspended_FailsPreconditionWhenNotConfigured(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{})

	// Act
	_, err := s.SetEnvironmentSuspended(connecttest.WithRequest(t, context.Background(), trustedRequest(suspendRequest(true))))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
