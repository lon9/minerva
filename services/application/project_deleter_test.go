package application_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/kubeclient"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/application"
)

func environmentCount(t *testing.T, c client.Client) int {
	t.Helper()
	var list paasv1beta1.EnvironmentList
	require.NoError(t, c.List(context.Background(), &list))
	return len(list.Items)
}

func TestProjectEnvironmentDeleter_DeletesOnlyTheProjectsEnvironments(t *testing.T) {
	// Arrange
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), environmentCRD("e2", "p1"), environmentCRD("e3", "other"))
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(c))

	// Act
	remaining, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	// Assert: the CRDs go; the count is what was found, so the caller polls
	// until the Namespaces are gone.
	require.NoError(t, err)
	require.Equal(t, 2, remaining)
	require.Equal(t, 1, environmentCount(t, c))
}

func TestProjectEnvironmentDeleter_ReportsNothingRemainingOnceTheyAreGone(t *testing.T) {
	c := environmentFakeClient(t, environmentCRD("e3", "other"))
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(c))

	remaining, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	require.NoError(t, err)
	require.Zero(t, remaining)
}

func TestProjectEnvironmentDeleter_FailsWhenAnEnvironmentCannotBeDeleted(t *testing.T) {
	c := environmentFakeClient(t, environmentCRD("e1", "p1"))
	d := application.NewProjectEnvironmentDeleter(c, failingEnvironmentDeleter{errors.New("apiserver down")})

	_, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	require.ErrorContains(t, err, "apiserver down")
}

func TestProjectEnvironmentDeleter_RejectsEmptyProjectID(t *testing.T) {
	c := environmentFakeClient(t, environmentCRD("e1", ""))
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(c))

	_, err := d.DeleteProjectEnvironments(context.Background(), "")

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	require.Equal(t, 1, environmentCount(t, c))
}

func projectNamespace(name, projectID string) *corev1.Namespace {
	return &corev1.Namespace{
		Name: name, Labels: map[string]string{paasv1beta1.LabelProjectID: projectID}}
}

func TestProjectEnvironmentDeleter_KeepsReportingWhileAnEnvironmentNamespaceIsTerminating(t *testing.T) {
	// Arrange: the Environment CRD is already gone but its Namespace still exists
	// (ADR-0074: IN_PROGRESS until the Namespace is gone).
	c := environmentFakeClient(t, projectNamespace("env-e1", "p1"), projectNamespace("env-e9", "other"))
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(c))

	// Act
	remaining, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, remaining)
}

func TestProjectEnvironmentDeleter_CountsAnEnvironmentAndItsNamespaceOnce(t *testing.T) {
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), projectNamespace("env-e1", "p1"))
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(c))

	remaining, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	require.NoError(t, err)
	require.Equal(t, 1, remaining)
}

func TestProjectEnvironmentDeleter_IgnoresTheStorageNamespace(t *testing.T) {
	// The storage Namespace carries the same project label but belongs to Storage.
	c := environmentFakeClient(t, projectNamespace("proj-p1-storage", "p1"))
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(c))

	remaining, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	require.NoError(t, err)
	require.Zero(t, remaining)
}

type failingEnvironmentDeleter struct{ err error }

func (f failingEnvironmentDeleter) DeleteEnvironmentOfDeletedProject(context.Context, string, string) error {
	return f.err
}

// hangingListClient blocks every List until its context ends, like an unreachable cluster.
type hangingListClient struct{ client.Client }

func (hangingListClient) List(ctx context.Context, _ client.ObjectList, _ ...client.ListOption) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestProjectEnvironmentDeleter_AHangingClusterFailsThePass(t *testing.T) {
	d := application.NewProjectEnvironmentDeleter(hangingListClient{environmentFakeClient(t)}, failingEnvironmentDeleter{},
		application.WithProjectClusterTimeout(100*time.Millisecond))

	start := time.Now()
	_, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	require.Less(t, time.Since(start), 5*time.Second)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// The poll runs every few seconds per cluster; it must ask the apiserver for the
// project's Environments only, not read every Environment and filter (IMP-17).
func TestProjectEnvironmentDeleter_ListsOnlyTheProjectsEnvironmentsFromTheAPIServer(t *testing.T) {
	// Arrange
	base := environmentFakeClient(t, environmentCRD("e1", "p1"), environmentCRD("e3", "other"))
	var unselected int
	c := interceptor.NewClient(base.(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*paasv1beta1.EnvironmentList); ok {
				lo := &client.ListOptions{}
				lo.ApplyOptions(opts)
				if lo.LabelSelector == nil || !lo.LabelSelector.Matches(labels.Set{paasv1beta1.LabelProjectID: "p1"}) ||
					lo.LabelSelector.Matches(labels.Set{paasv1beta1.LabelProjectID: "other"}) {
					unselected++
				}
			}
			return cl.List(ctx, list, opts...)
		},
	})
	d := application.NewProjectEnvironmentDeleter(c, application.NewEnvironmentDeleter(base))

	// Act
	remaining, err := d.DeleteProjectEnvironments(context.Background(), "p1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, remaining)
	require.Zero(t, unselected, "Environment LIST without the project-id label selector")
}

// onProjectDeleted calls the operator RPC with real deleters over clusters.
func onProjectDeleted(t *testing.T, clusters fakeClusters, clusterID string) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	t.Helper()
	routed := kubeclient.NewRouted(clusters)
	d := application.NewProjectEnvironmentDeleter(routed, application.NewEnvironmentDeleter(routed))
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithProjectDeleter(d))
	return s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{
		ProjectId: "p1", ClusterId: clusterID,
	})))
}

// stoppedClient fails every List the way a stopped cluster does.
func stoppedClient(t *testing.T) client.Client {
	t.Helper()
	return interceptedClient(t, interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
		},
	})
}

func TestServiceOperatorServer_OnProjectDeleted_AsksOnlyTheProjectsCluster(t *testing.T) {
	// Arrange: cluster a, which does not hold the Project, is down
	b := environmentFakeClient(t, environmentCRD("e1", "p1"))

	// Act
	resp, err := onProjectDeleted(t, fakeClusters{"a": stoppedClient(t), "b": b}, "b")

	// Assert
	require.NoError(t, err)
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, resp.GetStatus(), resp.GetReason())
	require.Zero(t, environmentCount(t, b))
}

func TestServiceOperatorServer_OnProjectDeleted_FailsWhileTheProjectsClusterIsDownOrUnknown(t *testing.T) {
	for name, clusterID := range map[string]string{"down": "a", "unknown": "gone"} {
		t.Run(name, func(t *testing.T) {
			resp, err := onProjectDeleted(t, fakeClusters{"a": stoppedClient(t), "b": environmentFakeClient(t)}, clusterID)

			require.NoError(t, err)
			require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, resp.GetStatus())
		})
	}
}

func TestServiceOperatorServer_OnProjectDeleted_RequiresTheCluster(t *testing.T) {
	_, err := onProjectDeleted(t, fakeClusters{"a": environmentFakeClient(t)}, "")

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

// A Project's deletion has its own grace period, during which the tenant can no
// longer turn a Volume's protection off, so the protection does not hold it.
func TestProjectEnvironmentDeleter_DeletesAProtectedVolumesEnvironment(t *testing.T) {
	// Arrange
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), &paasv1beta1.Volume{
		Name: "data", Namespace: paasv1beta1.NamespaceName("e1"),
		Spec: paasv1beta1.VolumeSpec{DeletionProtection: true},
	})
	deleter := application.NewEnvironmentDeleter(c)

	// Act
	_, err := application.NewProjectEnvironmentDeleter(c, deleter).DeleteProjectEnvironments(context.Background(), "p1")

	// Assert
	require.NoError(t, err)
	require.Zero(t, environmentCount(t, c))
}
