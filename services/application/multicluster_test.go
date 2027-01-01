package application_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/permcheck"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
	"github.com/lon9/minerva/services/application"
)

const (
	clusterAEnvID = "env-on-a"
	clusterBEnvID = "env-on-b"
)

// multiClusterFixture serves ApplicationService over the same wiring as
// cmd/application-admin: a Routed client plus the cluster interceptor, in front
// of two workload clusters, with one Environment on each.
type multiClusterFixture struct {
	clusterA, clusterB client.Client
	directory          *fakeEnvironmentDirectory
	rpc                applicationv1connect.ApplicationServiceClient
}

func readyEnvironmentOn(projectID, environmentID string) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: paasv1beta1.NamespaceName(environmentID),
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: environmentID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

func newMultiClusterFixture(t *testing.T, authz permcheck.Checker) multiClusterFixture {
	t.Helper()
	f := multiClusterFixture{
		clusterA: newClient(t, readyEnvironmentOn(testProject, clusterAEnvID)),
		clusterB: newClient(t, readyEnvironmentOn(testProject, clusterBEnvID)),
		directory: &fakeEnvironmentDirectory{envs: map[string]envensure.Info{
			testProject + "/" + clusterAEnvID: {ID: clusterAEnvID, ProjectID: testProject, ClusterID: "a"},
			testProject + "/" + clusterBEnvID: {ID: clusterBEnvID, ProjectID: testProject, ClusterID: "b"},
		}},
	}
	routed := kubeclient.NewRouted(fakeClusters{"a": f.clusterA, "b": f.clusterB})
	server := application.NewServer(application.NewService(routed, f.directory), authz)
	routing := kubeclient.NewClusterInterceptor(kubeclient.NewEnvironmentClusterLookup(f.directory))
	rpc := connect.NewServer(routing)
	applicationv1connect.RegisterApplicationServiceHandler(rpc, server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.rpc = applicationv1connect.NewApplicationServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL, connecthttp.WithReadMaxBytes(0))))
	return f
}

func countApplications(t *testing.T, c client.Client) int {
	t.Helper()
	var list paasv1beta1.ApplicationList
	require.NoError(t, c.List(context.Background(), &list))
	return len(list.Items)
}

func TestMultiCluster_CreateApplicationLandsOnTheEnvironmentsCluster(t *testing.T) {
	// Arrange
	f := newMultiClusterFixture(t, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := f.rpc.CreateApplication(connecttest.ClientRequest(context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, EnvironmentId: clusterBEnvID, DisplayName: "web", Name: "web",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, countApplications(t, f.clusterB))
	require.Equal(t, 0, countApplications(t, f.clusterA), "the Application leaked into another cluster")
}

func TestMultiCluster_ListApplicationsReadsOnlyTheEnvironmentsCluster(t *testing.T) {
	// Arrange: one Application on each cluster, in their own Environments.
	f := newMultiClusterFixture(t, authztest.NewAllowAllPermissionChecker())
	for envID, c := range map[string]client.Client{clusterAEnvID: f.clusterA, clusterBEnvID: f.clusterB} {
		require.NoError(t, c.Create(context.Background(), &paasv1beta1.Application{
			Name: "app-" + envID, Namespace: paasv1beta1.NamespaceName(envID),
			Labels: map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: envID}}))
	}

	// Act
	resp, err := f.rpc.ListApplications(connecttest.ClientRequest(context.Background(), withCaller(&applicationv1.ListApplicationsRequest{
		ProjectId: testProject, EnvironmentId: clusterAEnvID,
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetApplications(), 1)
	require.Equal(t, "app-"+clusterAEnvID, resp.GetApplications()[0].GetApplicationId())
}

func TestMultiCluster_UnknownEnvironmentIsNotFoundLikeAMissingApplication(t *testing.T) {
	// Arrange
	f := newMultiClusterFixture(t, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := f.rpc.GetApplication(connecttest.ClientRequest(context.Background(), withCaller(&applicationv1.GetApplicationRequest{
		ProjectId: testProject, EnvironmentId: "env-nowhere", ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestMultiCluster_DoesNotLookUpTheClusterBeforeAuthorization(t *testing.T) {
	// Arrange: a denied caller must not make Project Service resolve the
	// Environment, which would let them probe which ids exist.
	f := newMultiClusterFixture(t, authztest.NewDenyAllPermissionChecker())

	// Act
	_, err := f.rpc.GetApplication(connecttest.ClientRequest(context.Background(), withCaller(&applicationv1.GetApplicationRequest{
		ProjectId: testProject, EnvironmentId: clusterAEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, f.directory.got, "Project Service was asked about an Environment before the caller was authorized")
}

func TestMultiCluster_DeleteEnvironmentDoesNotTreatAnUnresolvableEnvironmentAsAlreadyDeleted(t *testing.T) {
	// Arrange: the lookup cannot find the Environment. A routed Get would then
	// answer NotFound, which the idempotent deleter reads as "nothing to do".
	routed := kubeclient.NewRouted(fakeClusters{"a": newClient(t), "b": newClient(t)})
	ctx := kubeclient.WithClusterLookup(context.Background(), func(context.Context) (string, error) {
		return "", kubeclient.ErrScopeNotFound
	})

	// Act
	err := application.NewEnvironmentDeleter(routed).DeleteEnvironment(ctx, testProject, clusterAEnvID)

	// Assert: failing keeps Project Service from dropping the row, so it retries.
	require.Error(t, err)
}
