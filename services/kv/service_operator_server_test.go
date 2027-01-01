package kv_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/kv"
)

func trustedRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func ordinaryUserRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

type fakeProjectDeleter struct {
	remaining    int
	err          error
	gotProjectID string
}

func (f *fakeProjectDeleter) DeleteProjectKVStores(_ context.Context, projectID string) (int, error) {
	f.gotProjectID = projectID
	return f.remaining, f.err
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsEnvironmentReader(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}
	s := kv.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert: kv-admin finds each Environment's workload cluster through Project Service.
	require.NoError(t, err)
	require.Equal(t, "proj-1", granter.GotProjectID)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, granter.GotRoles)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}
	s := kv.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.Error(t, err)
	require.Empty(t, granter.GotRoles, "an ordinary user must not make kv-admin grant itself roles")
}

func TestServiceOperatorServer_OnProjectDeleted_ReportsProgress(t *testing.T) {
	tests := map[string]struct {
		deleter *fakeProjectDeleter
		want    serviceoperatorv1.OnProjectDeletedResponse_Status
	}{
		"done once nothing remains":     {&fakeProjectDeleter{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE},
		"in progress while terminating": {&fakeProjectDeleter{remaining: 2}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS},
		"failed when the delete fails":  {&fakeProjectDeleter{err: errors.New("apiserver down")}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := kv.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, kv.WithProjectDeleter(tc.deleter))

			// Act
			resp, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "p1", tc.deleter.gotProjectID)
		})
	}
}

func TestServiceOperatorServer_OnProjectDeleted_Refusals(t *testing.T) {
	t.Run("untrusted caller", func(t *testing.T) {
		// Arrange
		d := &fakeProjectDeleter{}
		s := kv.NewServiceOperatorServer(nil, kv.WithProjectDeleter(d))

		// Act
		_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

		// Assert
		require.Error(t, err)
		require.Empty(t, d.gotProjectID, "nothing is deleted for an ordinary user")
	})
	t.Run("empty project id", func(t *testing.T) {
		// Arrange
		s := kv.NewServiceOperatorServer(nil, kv.WithProjectDeleter(&fakeProjectDeleter{}))

		// Act
		_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{})))

		// Assert
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	t.Run("not configured fails explicitly instead of reporting success", func(t *testing.T) {
		// Arrange
		s := kv.NewServiceOperatorServer(nil)

		// Act
		_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

		// Assert
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	})
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsThePermissionSpecsAndTheLifecycle(t *testing.T) {
	// Arrange
	s := kv.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	resp, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	require.NoError(t, err)
	keys := map[string]bool{}
	for _, p := range resp.GetPermissions() {
		keys[p.GetKey()] = true
	}
	for _, key := range kv.AllPermissionKeys {
		require.True(t, keys[key], key)
	}
	lifecycle := resp.GetLifecycle()
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lifecycle.GetEnablement())
	require.True(t, lifecycle.GetHandlesProjectDeletion())
	require.Len(t, lifecycle.GetDependsOn(), 2)
	require.Equal(t, "iam", lifecycle.GetDependsOn()[0].GetServiceName())
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, lifecycle.GetDependsOn()[0].GetKind())
	// Project Service calls OnEnvironmentDeleted before Application removes the Namespace.
	require.Equal(t, "application", lifecycle.GetDependsOn()[1].GetServiceName())
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_CLEANUP, lifecycle.GetDependsOn()[1].GetKind())
}

func TestServiceOperatorServer_DescribeCatalog_RejectsAnOrdinaryUser(t *testing.T) {
	// Act
	_, err := kv.NewServiceOperatorServer(nil).DescribeCatalog(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	require.Error(t, err)
}

func TestProjectKVDeleter_DeletesEveryKVStoreOfTheProjectOnly(t *testing.T) {
	// Arrange
	other := func(k *paasv1beta1.KVStore) { k.Labels[paasv1beta1.LabelProjectID] = "proj-other" }
	c := newClient(t, existingKV(1, "a"), existingKV(2, "b"), existingKV(3, "c", other))
	d := kv.NewProjectKVDeleter(c)

	// Act
	found, err := d.DeleteProjectKVStores(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 2, found)
	var gone paasv1beta1.KVStore
	require.True(t, apierrors.IsNotFound(c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: kvID(1)}, &gone)))
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: kvID(3)}, &gone), "another project's KVStore stays")

	again, err := d.DeleteProjectKVStores(context.Background(), testProject)
	require.NoError(t, err)
	require.Zero(t, again, "a second pass finds nothing left")
}

func TestProjectKVDeleter_RejectsAnEmptyProjectID(t *testing.T) {
	// Act
	_, err := kv.NewProjectKVDeleter(newClient(t)).DeleteProjectKVStores(context.Background(), "")

	// Assert
	require.ErrorIs(t, err, kv.ErrInvalidArgument)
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

// onProjectDeleted calls the operator RPC with a real deleter over clusters.
func onProjectDeleted(t *testing.T, clusters fakeClusters, clusterID string) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	t.Helper()
	s := kv.NewServiceOperatorServer(&authztest.FakeRoleGranter{},
		kv.WithProjectDeleter(kv.NewProjectKVDeleter(kubeclient.NewRouted(clusters))))
	return s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{
		ProjectId: testProject, ClusterId: clusterID,
	})))
}

func TestServiceOperatorServer_OnProjectDeleted_AsksOnlyTheProjectsCluster(t *testing.T) {
	// Arrange: cluster a, which does not hold the Project, is down
	b := newClient(t, existingKV(1, "one"))

	// Act
	resp, err := onProjectDeleted(t, fakeClusters{clients: map[string]client.Client{"a": newClient(t), "b": b}, unreachable: map[string]bool{"a": true}}, "b")

	// Assert
	require.NoError(t, err)
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, resp.GetStatus(), resp.GetReason())
}

func TestServiceOperatorServer_OnProjectDeleted_FailsWhileTheProjectsClusterIsDownOrUnknown(t *testing.T) {
	for name, clusterID := range map[string]string{"down": "a", "unknown": "gone"} {
		t.Run(name, func(t *testing.T) {
			b := newClient(t)
			resp, err := onProjectDeleted(t, fakeClusters{clients: map[string]client.Client{"a": newClient(t), "b": b}, unreachable: map[string]bool{"a": true}}, clusterID)

			require.NoError(t, err)
			require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, resp.GetStatus())
		})
	}
}

func TestServiceOperatorServer_OnProjectDeleted_RequiresTheCluster(t *testing.T) {
	b := newClient(t)
	_, err := onProjectDeleted(t, fakeClusters{clients: map[string]client.Client{"a": newClient(t), "b": b}, unreachable: map[string]bool{"a": true}}, "")

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}
