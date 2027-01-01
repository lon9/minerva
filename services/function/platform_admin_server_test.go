package function_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func operatorRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

type fakeAcrossLister struct {
	items []function.Summary
	next  string
	err   error

	calls                int
	gotProject, gotToken string
	gotPageSize          int
}

func (f *fakeAcrossLister) ListAcrossProjects(_ context.Context, projectID string, pageSize int, token string) ([]function.Summary, string, error) {
	f.calls++
	f.gotProject, f.gotPageSize, f.gotToken = projectID, pageSize, token
	return f.items, f.next, f.err
}

func TestPlatformAdminServer_ListFunctionsAcrossProjects_ForwardsFiltersAndConvertsEachSummary(t *testing.T) {
	// Arrange
	fn := existingFunction("fn-1", "orders")
	fn.Spec.Invocation.Auth = paasv1beta1.FunctionAuthPublic
	fn.Spec.ActiveVersionRef = "fv-1"
	fn.Status.Hostname = "orders.apps.example.com"
	lister := &fakeAcrossLister{items: []function.Summary{{ClusterID: "c1", Function: *fn}}, next: "tok-2"}
	s := function.NewPlatformAdminServer(lister)

	// Act
	resp, err := s.ListFunctionsAcrossProjects(connecttest.WithRequest(t, context.Background(), operatorRequest(&functionv1.ListFunctionsAcrossProjectsRequest{
		ProjectId: testProject, PageSize: 10, PageToken: "tok-1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, lister.gotProject)
	require.Equal(t, 10, lister.gotPageSize)
	require.Equal(t, "tok-1", lister.gotToken)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
	require.Len(t, resp.GetFunctions(), 1)
	got := resp.GetFunctions()[0]
	require.Equal(t, "fn-1", got.GetFunctionId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, "c1", got.GetClusterId())
	require.Equal(t, "orders", got.GetName())
	require.Equal(t, "orders.apps.example.com", got.GetHostname())
	require.Equal(t, "PUBLIC", got.GetInvocationAuth())
	require.Equal(t, "fv-1", got.GetActiveVersionRef())
}

func TestPlatformAdminServer_ListFunctionsAcrossProjects_ReportsIAMWhenAuthIsUnset(t *testing.T) {
	// Arrange
	lister := &fakeAcrossLister{items: []function.Summary{{Function: *existingFunction("fn-1", "orders")}}}
	s := function.NewPlatformAdminServer(lister)

	// Act
	resp, err := s.ListFunctionsAcrossProjects(connecttest.WithRequest(t, context.Background(), operatorRequest(&functionv1.ListFunctionsAcrossProjectsRequest{})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "IAM", resp.GetFunctions()[0].GetInvocationAuth())
}

func TestPlatformAdminServer_ListFunctionsAcrossProjects_AdmitsATrustedSystemService(t *testing.T) {
	// Arrange
	lister := &fakeAcrossLister{}
	s := function.NewPlatformAdminServer(lister)

	// Act
	_, err := s.ListFunctionsAcrossProjects(connecttest.WithRequest(t, context.Background(), trustedRequest(&functionv1.ListFunctionsAcrossProjectsRequest{})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, lister.calls)
}

func TestPlatformAdminServer_ListFunctionsAcrossProjects_DeniesATenantUser(t *testing.T) {
	// Arrange
	lister := &fakeAcrossLister{}
	s := function.NewPlatformAdminServer(lister)
	req := &functionv1.ListFunctionsAcrossProjectsRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.ListFunctionsAcrossProjects(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, lister.calls)
}

func TestPlatformAdminServer_ListFunctionsAcrossProjects_HidesListerErrorDetails(t *testing.T) {
	// Arrange
	s := function.NewPlatformAdminServer(&fakeAcrossLister{err: errors.New("cluster c2: dial tcp 10.0.0.1: refused")})

	// Act
	_, err := s.ListFunctionsAcrossProjects(connecttest.WithRequest(t, context.Background(), operatorRequest(&functionv1.ListFunctionsAcrossProjectsRequest{})))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "10.0.0.1")
}

func TestPlatformAdminServer_ListFunctionsAcrossProjects_RejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	s := function.NewPlatformAdminServer(function.NewAcrossProjectsLister(newClient(t), nil))

	// Act
	_, err := s.ListFunctionsAcrossProjects(connecttest.WithRequest(t, context.Background(), operatorRequest(&functionv1.ListFunctionsAcrossProjectsRequest{PageToken: "!!not-a-token"})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func fnIn(ns, name, project string) *paasv1beta1.Function {
	return &paasv1beta1.Function{Name: name, Namespace: ns, Labels: map[string]string{
		paasv1beta1.LabelProjectID: project, paasv1beta1.LabelEnvironmentID: "e-" + ns,
	}}
}

func TestAcrossProjectsLister_PagesInStableOrderAndFiltersByProject(t *testing.T) {
	// Arrange
	l := function.NewAcrossProjectsLister(newClient(t,
		fnIn("env-b", "fn-2", "p1"), fnIn("env-a", "fn-3", "p1"), fnIn("env-a", "fn-1", "p2")), nil)

	// Act
	page1, next, err1 := l.ListAcrossProjects(context.Background(), "", 2, "")
	page2, next2, err2 := l.ListAcrossProjects(context.Background(), "", 2, next)
	filtered, _, err3 := l.ListAcrossProjects(context.Background(), "p1", 0, "")

	// Assert
	require.NoError(t, err1)
	require.NoError(t, err2)
	require.NoError(t, err3)
	require.Equal(t, []string{"fn-1", "fn-3"}, names(page1))
	require.NotEmpty(t, next)
	require.Equal(t, []string{"fn-2"}, names(page2))
	require.Empty(t, next2)
	require.Equal(t, []string{"fn-3", "fn-2"}, names(filtered))
}

func names(items []function.Summary) []string {
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].Function.Name
	}
	return out
}

func TestAcrossProjectsLister_ListsClustersInParallel(t *testing.T) {
	// Arrange: each List waits for the other cluster's List, so a sequential walk never gets past
	// the first cluster.
	var entered sync.WaitGroup
	entered.Add(2)
	c := newClientWith(t, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			entered.Done()
			done := make(chan struct{})
			go func() { entered.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				return errors.New("the other cluster was never listed concurrently")
			}
			return cl.List(ctx, list, opts...)
		},
	}, fnIn("env-a", "fn-1", "p1"))
	l := function.NewAcrossProjectsLister(c, kubeclient.StaticClusters("c1", "c2"))

	// Act
	got, _, err := l.ListAcrossProjects(context.Background(), "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "c1", got[0].ClusterID)
	require.Equal(t, "c2", got[1].ClusterID)
}

func TestAcrossProjectsLister_NamesTheFailingCluster(t *testing.T) {
	// Arrange
	c := newClientWith(t, interceptor.Funcs{
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			return errors.New("apiserver down")
		},
	})
	l := function.NewAcrossProjectsLister(c, kubeclient.StaticClusters("c1"))

	// Act
	_, _, err := l.ListAcrossProjects(context.Background(), "", 0, "")

	// Assert
	require.ErrorContains(t, err, "cluster c1")
}

func newClientWith(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithInterceptorFuncs(funcs).Build()
}
