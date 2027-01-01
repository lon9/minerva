package application_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/guardcheck"
	"github.com/lon9/minerva/pkg/taskowner"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
	"github.com/lon9/minerva/services/application"
)

// fakeVolumeOps counts the calls the Connect handler forwards.
type fakeVolumeOps struct {
	view  *application.VolumeView
	calls int
	err   error
	// created is the input of the last CreateVolume.
	created application.VolumeCreateInput
}

func (f *fakeVolumeOps) CreateVolume(_ context.Context, in application.VolumeCreateInput) (*application.VolumeView, error) {
	f.calls++
	f.created = in
	return f.view, f.err
}

func (f *fakeVolumeOps) GetVolume(context.Context, string, string, string) (*application.VolumeView, error) {
	f.calls++
	return f.view, f.err
}

func (f *fakeVolumeOps) ListVolumes(context.Context, string, string, string, int, string) ([]application.VolumeView, string, error) {
	f.calls++
	return nil, "", f.err
}

func (f *fakeVolumeOps) UpdateVolume(context.Context, application.VolumeUpdateInput) (*application.VolumeView, error) {
	f.calls++
	return f.view, f.err
}

func (f *fakeVolumeOps) DeleteVolume(context.Context, string, string, string) error {
	f.calls++
	return f.err
}

func newVolumeServer(ops *fakeVolumeOps, authz *authztest.FakePermissionChecker) *application.Server {
	return application.NewServer(&fakeApplicationOps{}, authz, application.WithVolumes(ops))
}

func TestServer_VolumeRPCs_RequireTheMatchingPermissionOnTheProject(t *testing.T) {
	type call func(*application.Server) error
	ctx := context.Background()
	cases := map[string]struct {
		key  string
		call call
	}{
		"CreateVolume": {"application.volumes.create", func(s *application.Server) error {
			_, err := s.CreateVolume(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.CreateVolumeRequest{ProjectId: testProject})))
			return err
		}},
		"UpdateVolume": {"application.volumes.update", func(s *application.Server) error {
			_, err := s.UpdateVolume(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateVolumeRequest{ProjectId: testProject})))
			return err
		}},
		"DeleteVolume": {"application.volumes.delete", func(s *application.Server) error {
			_, err := s.DeleteVolume(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.DeleteVolumeRequest{ProjectId: testProject})))
			return err
		}},
		"GetVolume": {"application.volumes.read", func(s *application.Server) error {
			_, err := s.GetVolume(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.GetVolumeRequest{ProjectId: testProject})))
			return err
		}},
		"ListVolumes": {"application.volumes.read", func(s *application.Server) error {
			_, err := s.ListVolumes(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListVolumesRequest{ProjectId: testProject})))
			return err
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: denied everything, and a checker that records the key it was asked
			ops := &fakeVolumeOps{view: &application.VolumeView{}}
			denied := newVolumeServer(ops, authztest.NewDenyAllPermissionChecker())
			recording := authztest.NewAllowAllPermissionChecker()

			// Act
			deniedErr := tc.call(denied)
			_ = tc.call(newVolumeServer(&fakeVolumeOps{view: &application.VolumeView{}}, recording))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(deniedErr))
			require.Zero(t, ops.calls, "a denied caller must not reach the service")
			require.Equal(t, tc.key, recording.GotPermissionKey)
			require.Equal(t, testProject, recording.GotProjectID)
		})
	}
}

func TestServer_VolumeRPCs_DenyBeforeSayingVolumesAreDisabled(t *testing.T) {
	// Arrange: no WithVolumes, so an unauthorised caller must not learn that.
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewDenyAllPermissionChecker())

	// Act
	_, err := s.GetVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetVolumeRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestServer_VolumeRPCs_AreUnimplementedWhenNotEnabled(t *testing.T) {
	// Arrange
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetVolumeRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

// Every VolumeService RPC must reach requirePermission (INV-07).
func TestEveryVolumeRPCReachesTheAuthorisationGuard(t *testing.T) {
	// Arrange
	handler := reflect.TypeOf((*applicationv1connect.VolumeServiceHandler)(nil)).Elem()

	// Act
	unguarded, err := guardcheck.Unguarded(".", "Server", handler, []string{"requirePermission"}, nil)

	// Assert
	require.NoError(t, err)
	require.Empty(t, unguarded, "RPCs without an authorisation guard")
}

func TestServer_CreateVolume_PassesTheAccessModeThrough(t *testing.T) {
	// Arrange
	ops := &fakeVolumeOps{view: &application.VolumeView{Volume: *existingVolume(testVolumeID, "shared", 1, true)}}
	s := newVolumeServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateVolumeRequest{
		ProjectId: testProject, AccessMode: applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteMany, ops.created.AccessMode)
	require.Equal(t, applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_ONCE, resp.GetAccessMode(), "the stored Volume's mode is reported")
}

func TestServer_CreateVolume_ReportsRWXNotEnabledAsFailedPrecondition(t *testing.T) {
	// Arrange
	ops := &fakeVolumeOps{err: application.ErrRWXNotEnabled}
	s := newVolumeServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateVolumeRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestServer_CreateVolume_WithATaskNeedsTheDeletePermissionToo(t *testing.T) {
	// Arrange
	ops := &fakeVolumeOps{view: &application.VolumeView{Volume: *existingVolume(testVolumeID, "data", 1, true)}}
	s := newVolumeServer(ops, authztest.NewAllowOnlyPermissionChecker("application.volumes.create"))

	// Act
	_, err := s.CreateVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateVolumeRequest{ProjectId: testProject, TaskId: "task-1"})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls, "nothing is created when the caller could not delete it")
}

func TestServer_CreateVolume_PassesTheTaskIDThrough(t *testing.T) {
	// Arrange
	ops := &fakeVolumeOps{view: &application.VolumeView{Volume: *existingVolume(testVolumeID, "data", 1, true)}}
	s := newVolumeServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateVolumeRequest{ProjectId: testProject, TaskId: "task-1"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "task-1", ops.created.TaskID)
}

func TestServer_CreateVolume_ReportsAClosedTaskAsFailedPrecondition(t *testing.T) {
	// Arrange
	ops := &fakeVolumeOps{err: taskowner.ErrNotOpen}
	s := newVolumeServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateVolume(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateVolumeRequest{ProjectId: testProject, TaskId: "task-1"})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
