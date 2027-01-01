package workspace_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/workspace"
)

func withCaller[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func TestEveryRPCNeedsItsPermission(t *testing.T) {
	ctx := context.Background()
	p, e := testProject, testEnvID
	cases := map[string]struct {
		key  string
		call func(*workspace.Server) error
	}{
		"CreateWorkspace": {workspace.PermissionCreate, func(s *workspace.Server) error {
			_, err := s.CreateWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.CreateWorkspaceRequest{ProjectId: p, EnvironmentId: e, Name: "a", Image: testImage})))
			return err
		}},
		"GetWorkspace": {workspace.PermissionRead, func(s *workspace.Server) error {
			_, err := s.GetWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.GetWorkspaceRequest{ProjectId: p})))
			return err
		}},
		"ListWorkspaces": {workspace.PermissionRead, func(s *workspace.Server) error {
			_, err := s.ListWorkspaces(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ListWorkspacesRequest{ProjectId: p})))
			return err
		}},
		"ListWorkspaceImages": {workspace.PermissionRead, func(s *workspace.Server) error {
			_, err := s.ListWorkspaceImages(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ListWorkspaceImagesRequest{ProjectId: p})))
			return err
		}},
		"DeleteWorkspace": {workspace.PermissionDelete, func(s *workspace.Server) error {
			_, err := s.DeleteWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.DeleteWorkspaceRequest{ProjectId: p})))
			return err
		}},
		"ExecCommand": {workspace.PermissionExec, func(s *workspace.Server) error {
			_, err := s.ExecCommand(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ExecCommandRequest{ProjectId: p})))
			return err
		}},
		"WriteFile": {workspace.PermissionExec, func(s *workspace.Server) error {
			_, err := s.WriteFile(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.WriteFileRequest{ProjectId: p})))
			return err
		}},
		"ReadFile": {workspace.PermissionExec, func(s *workspace.Server) error {
			_, err := s.ReadFile(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ReadFileRequest{ProjectId: p})))
			return err
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := readyFixture(t)
			authz := authztest.NewDenyAllPermissionChecker()

			err := tc.call(workspace.NewServer(f.svc, authz))

			assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			assert.Equal(t, tc.key, authz.GotPermissionKey)
			assert.Equal(t, p, authz.GotProjectID)
			assert.Empty(t, f.exec.calls)
		})
	}
}

func TestCreatingAnInternetWorkspaceNeedsASecondPermission(t *testing.T) {
	req := &workspacev1.CreateWorkspaceRequest{ProjectId: testProject, EnvironmentId: testEnvID, Name: "a", Image: testImage,
		Network: workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_INTERNET}
	f := newFixture(t, nil)

	_, err := workspace.NewServer(f.svc, authztest.NewAllowOnlyPermissionChecker(workspace.PermissionCreate)).
		CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	res, err := workspace.NewServer(f.svc, authztest.NewAllowOnlyPermissionChecker(workspace.PermissionCreate, workspace.PermissionUseInternet)).
		CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	require.NoError(t, err)
	assert.Equal(t, workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_INTERNET, res.GetNetwork())
	assert.Equal(t, "Provisioning", res.GetStatus().GetReason())
}

func TestAnUnknownNetworkIsRefused(t *testing.T) {
	f := newFixture(t, nil)

	_, err := workspace.NewServer(f.svc, authztest.NewAllowAllPermissionChecker()).CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(&workspacev1.CreateWorkspaceRequest{ProjectId: testProject, EnvironmentId: testEnvID, Name: "a", Image: testImage, Network: 9})))

	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestExecRecordsTheCommandButNoOutput(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = func(_ execCall, stdout, _ io.Writer) (int, error) {
		_, err := io.WriteString(stdout, "SECRET-OUTPUT")
		return 0, err
	}
	audit := &auditlogtest.Recorder{}
	server := workspace.NewServer(f.svc, authztest.NewAllowAllPermissionChecker(), workspace.WithAuditRecorder(audit))
	req := &workspacev1.ExecCommandRequest{ProjectId: testProject, EnvironmentId: testEnvID, WorkspaceId: wsID(1),
		Command: []string{"echo", strings.Repeat("\"", 10_000)}}

	res, err := server.ExecCommand(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	require.NoError(t, err)
	require.NotNil(t, res.ExitCode, "a zero exit code is reported")
	require.Len(t, audit.Events, 1)
	event := audit.Events[0]
	assert.Equal(t, "workspace.commands.exec", event.Action)
	assert.Contains(t, event.Metadata, `"command_truncated":"true"`)
	assert.Contains(t, event.Metadata, "echo")
	assert.NotContains(t, event.Metadata, "SECRET-OUTPUT")
	assert.Less(t, len(event.Metadata), 16<<10, "the audit writer refuses more")
}

func TestARefusedExecIsNotRecordedAsRun(t *testing.T) {
	f := newFixture(t, nil)
	audit := &auditlogtest.Recorder{}
	server := workspace.NewServer(f.svc, authztest.NewAllowAllPermissionChecker(), workspace.WithAuditRecorder(audit))

	_, err := server.ExecCommand(connecttest.WithRequest(t, context.Background(), withCaller(&workspacev1.ExecCommandRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, WorkspaceId: wsID(1), Command: []string{"ls"}})))

	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	assert.Empty(t, audit.Events)
}

func TestReadFileReturnsBinaryAsData(t *testing.T) {
	for content, isText := range map[string]bool{"hello": true, "\xff\x00": false} {
		f := readyFixture(t)
		f.exec.run = func(_ execCall, stdout, stderr io.Writer) (int, error) {
			_, _ = io.WriteString(stderr, sum(content)+"  -\n")
			_, err := io.WriteString(stdout, content)
			return 0, err
		}

		res, err := workspace.NewServer(f.svc, authztest.NewAllowAllPermissionChecker()).ReadFile(connecttest.WithRequest(t, context.Background(), withCaller(&workspacev1.ReadFileRequest{ProjectId: testProject, EnvironmentId: testEnvID, WorkspaceId: wsID(1), Path: "a"})))

		require.NoError(t, err)
		_, text := res.GetContent().(*workspacev1.ReadFileResponse_Text)
		assert.Equal(t, isText, text)
	}
}

func TestPermissionsOutOfTheBasicRoles(t *testing.T) {
	tiers := map[string]string{}
	for _, spec := range workspace.PermissionSpecs {
		tiers[spec.Key] = spec.Tier.String()
	}
	for _, key := range []string{workspace.PermissionCreate, workspace.PermissionExec, workspace.PermissionUseInternet} {
		assert.Equal(t, "admin", tiers[key], key)
	}
	assert.Len(t, tiers, len(workspace.AllPermissionKeys))
	for _, role := range workspace.PredefinedRoleSpecs {
		if role.Name == workspace.OperatorRole {
			assert.NotContains(t, role.PermissionKeys, workspace.PermissionUseInternet)
		}
	}
}

func TestShowingAVolumeNeedsTheMountVolumePermission(t *testing.T) {
	req := &workspacev1.CreateWorkspaceRequest{ProjectId: testProject, EnvironmentId: testEnvID, Name: "a", Image: testImage,
		Volumes: []*workspacev1.WorkspaceVolume{{VolumeId: testVolumeID, MountPath: "/repo"}}}
	f := newFixture(t, []client.Object{rwxVolume(testVolumeID, nil)})

	denied := authztest.NewAllowOnlyPermissionChecker(workspace.PermissionCreate)
	_, err := workspace.NewServer(f.svc, denied).CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	assert.Equal(t, workspace.PermissionMountVolume, denied.GotPermissionKey)

	res, err := workspace.NewServer(f.svc, authztest.NewAllowOnlyPermissionChecker(workspace.PermissionCreate, workspace.PermissionMountVolume)).
		CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	require.NoError(t, err)
	require.Len(t, res.GetVolumes(), 1)
	assert.Equal(t, "/repo", res.GetVolumes()[0].GetMountPath())
}

func TestMountVolumeIsAdminTierAndNotInTheOperatorRole(t *testing.T) {
	tiers := map[string]string{}
	for _, spec := range workspace.PermissionSpecs {
		tiers[spec.Key] = spec.Tier.String()
	}
	assert.Equal(t, "admin", tiers[workspace.PermissionMountVolume])
	for _, role := range workspace.PredefinedRoleSpecs {
		assert.NotContains(t, role.PermissionKeys, workspace.PermissionMountVolume)
	}
}

func TestReachingAnApplicationNeedsTheUseApplicationPermission(t *testing.T) {
	// Arrange
	req := &workspacev1.CreateWorkspaceRequest{ProjectId: testProject, EnvironmentId: testEnvID, Name: "a", Image: testImage,
		ApplicationAccess: []*workspacev1.WorkspaceApplicationAccess{{Application: "postgres", Ports: []int32{5432}}}}
	f := newFixture(t, accessApp(nil))

	// Act
	denied := authztest.NewAllowOnlyPermissionChecker(workspace.PermissionCreate, workspace.PermissionUseInternet)
	_, deniedErr := workspace.NewServer(f.svc, denied).CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	res, err := workspace.NewServer(f.svc, authztest.NewAllowOnlyPermissionChecker(workspace.PermissionCreate, workspace.PermissionUseApplication)).
		CreateWorkspace(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	// Assert
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(deniedErr))
	assert.Equal(t, workspace.PermissionUseApplication, denied.GotPermissionKey)
	require.NoError(t, err)
	require.Len(t, res.GetApplicationAccess(), 1)
	assert.Equal(t, []int32{5432}, res.GetApplicationAccess()[0].GetPorts())
}

func TestUseApplicationIsAdminTierAndNotInTheOperatorRole(t *testing.T) {
	tiers := map[string]string{}
	for _, spec := range workspace.PermissionSpecs {
		tiers[spec.Key] = spec.Tier.String()
	}
	assert.Equal(t, "admin", tiers[workspace.PermissionUseApplication])
	for _, role := range workspace.PredefinedRoleSpecs {
		assert.NotContains(t, role.PermissionKeys, workspace.PermissionUseApplication)
	}
}
