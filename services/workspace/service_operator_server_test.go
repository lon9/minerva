package workspace_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/kubeclient"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/workspace"
)

func systemService[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-project")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestListAndDeleteThroughTheHandler(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, []client.Object{existingWorkspace(2, paasv1beta1.WorkspacePhaseFailed), existingWorkspace(1, paasv1beta1.WorkspacePhaseReady)})
	server := workspace.NewServer(f.svc, authztest.NewAllowAllPermissionChecker())

	first, err := server.ListWorkspaces(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ListWorkspacesRequest{ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 1})))
	require.NoError(t, err)
	require.Len(t, first.GetWorkspaces(), 1)
	assert.Equal(t, wsID(1), first.GetWorkspaces()[0].GetWorkspaceId())
	second, err := server.ListWorkspaces(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ListWorkspacesRequest{ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 1, PageToken: first.GetNextPageToken()})))
	require.NoError(t, err)
	assert.Equal(t, wsID(2), second.GetWorkspaces()[0].GetWorkspaceId())

	_, err = server.DeleteWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.DeleteWorkspaceRequest{ProjectId: testProject, EnvironmentId: testEnvID, WorkspaceId: wsID(1)})))
	require.NoError(t, err)
	_, err = server.GetWorkspace(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.GetWorkspaceRequest{ProjectId: testProject, EnvironmentId: testEnvID, WorkspaceId: wsID(1)})))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	images, err := server.ListWorkspaceImages(connecttest.WithRequest(t, ctx, withCaller(&workspacev1.ListWorkspaceImagesRequest{ProjectId: testProject})))
	require.NoError(t, err)
	assert.Equal(t, []string{testImage}, images.GetImages())
	assert.Equal(t, testHost+"/"+testProject+"/", images.GetProjectImagePrefix())
}

func TestCleanupHooks(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, []client.Object{existingWorkspace(1, paasv1beta1.WorkspacePhaseReady)})
	operator := workspace.NewServiceOperatorServer(nil, f.svc)

	_, err := operator.OnProjectDeleted(connecttest.WithRequest(t, ctx, withCaller(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject})))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "a user must not delete a project's workspaces")

	_, err = operator.OnEnvironmentDeleted(connecttest.WithRequest(t, ctx, systemService(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: testProject, EnvironmentId: testEnvID})))
	require.NoError(t, err)
	res, err := operator.OnProjectDeleted(connecttest.WithRequest(t, ctx, systemService(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: testProject, ClusterId: "c1"})))
	require.NoError(t, err)
	assert.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, res.GetStatus())
}

func TestDescribeCatalogDeclaresTheRoles(t *testing.T) {
	res, err := workspace.NewServiceOperatorServer(nil, nil).DescribeCatalog(connecttest.WithRequest(t, context.Background(), systemService(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	assert.Len(t, res.GetPermissions(), len(workspace.AllPermissionKeys))
	assert.Len(t, res.GetPredefinedRoles(), 2)
	assert.True(t, res.GetLifecycle().GetHandlesProjectDeletion())
}

// fakeClusters is a kubeclient.Routed source; a cluster named in unreachable cannot be used.
type fakeClusters struct {
	clients     map[string]client.Client
	unreachable map[string]bool
}

func (f fakeClusters) Client(id string) (client.Client, error) {
	c, ok := f.clients[id]
	if !ok || f.unreachable[id] {
		return nil, errors.New("cluster " + id + " cannot be reached")
	}
	return c, nil
}

func (f fakeClusters) ClusterIDs() []string { return slices.Sorted(maps.Keys(f.clients)) }

// onProjectDeleted calls the operator RPC with a real service over clusters, of which a is
// down and b holds one workspace.
func onProjectDeleted(t *testing.T, clusterID string) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	t.Helper()
	b := newFixture(t, []client.Object{existingWorkspace(1, paasv1beta1.WorkspacePhaseReady)}).kube
	clusters := fakeClusters{clients: map[string]client.Client{"a": b, "b": b}, unreachable: map[string]bool{"a": true}}
	service := workspace.NewService(kubeclient.NewRouted(clusters), directory{}, &fakeExecutor{})
	operator := workspace.NewServiceOperatorServer(nil, service)
	return operator.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), systemService(&serviceoperatorv1.OnProjectDeletedRequest{
		ProjectId: testProject, ClusterId: clusterID,
	})))
}

func TestOnProjectDeletedAsksOnlyTheProjectsCluster(t *testing.T) {
	resp, err := onProjectDeleted(t, "b")

	require.NoError(t, err)
	assert.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, resp.GetStatus(), resp.GetReason())
}

func TestOnProjectDeletedFailsWhileTheProjectsClusterIsDownOrUnknown(t *testing.T) {
	for name, clusterID := range map[string]string{"down": "a", "unknown": "gone"} {
		t.Run(name, func(t *testing.T) {
			resp, err := onProjectDeleted(t, clusterID)

			require.NoError(t, err)
			assert.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, resp.GetStatus())
		})
	}
}

func TestOnProjectDeletedRequiresTheCluster(t *testing.T) {
	_, err := onProjectDeleted(t, "")

	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}
