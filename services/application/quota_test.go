package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/application"
)

// fakeQuota records every reservation and can refuse positive ones.
type fakeQuota struct {
	calls []quotaCall
	// failPositive makes a reservation (delta > 0) fail with this error.
	failPositive error
	// failNegative makes a return (delta < 0) fail with this error.
	failNegative error
}

type quotaCall struct {
	projectID string
	delta     int
}

func (f *fakeQuota) ReserveApplications(_ context.Context, projectID string, delta int) error {
	f.calls = append(f.calls, quotaCall{projectID, delta})
	if delta > 0 && f.failPositive != nil {
		return f.failPositive
	}
	if delta < 0 && f.failNegative != nil {
		return f.failNegative
	}
	return nil
}

func (f *fakeQuota) net() int {
	n := 0
	for _, c := range f.calls {
		n += c.delta
	}
	return n
}

func newQuotaService(c client.Client, q application.QuotaReserver) *application.Service {
	return application.NewService(c, newDirectory(), application.WithQuota(q))
}

func TestService_CreateApplication_ReservesOneUnitForTheProject(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	s := newQuotaService(newClient(t, readyEnvironment(testProject)), quota)

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []quotaCall{{testProject, 1}}, quota.calls)
}

func TestService_CreateApplication_ClusterFullCreatesNothing(t *testing.T) {
	// Arrange
	quota := &fakeQuota{failPositive: application.ErrQuotaExceeded}
	c := newClient(t, readyEnvironment(testProject))
	s := newQuotaService(c, quota)

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.ErrorIs(t, err, application.ErrQuotaExceeded)
	var apps paasv1beta1.ApplicationList
	require.NoError(t, c.List(context.Background(), &apps, client.InNamespace(testNS)))
	require.Empty(t, apps.Items)
}

func TestService_CreateApplication_ReturnsTheUnitWhenTheCreateFails(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	failing := interceptedClient(t, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*paasv1beta1.Application); ok {
				return errors.New("etcd unavailable")
			}
			return c.Create(ctx, obj, opts...)
		},
	}, readyEnvironment(testProject))
	s := newQuotaService(failing, quota)

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.Error(t, err)
	require.Equal(t, 0, quota.net(), "calls: %v", quota.calls)
	require.Len(t, quota.calls, 2)
}

func TestService_CreateApplication_ReservesNothingForRejectedRequests(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	c := newClient(t, readyEnvironment(testProject))
	s := newQuotaService(c, quota)
	_, err := s.CreateApplication(context.Background(), createInput())
	require.NoError(t, err)
	quota.calls = nil

	invalid := createInput()
	invalid.Name = ""
	duplicateName := createInput()

	// Act / Assert
	_, err = s.CreateApplication(context.Background(), invalid)
	require.ErrorIs(t, err, application.ErrInvalidArgument)
	_, err = s.CreateApplication(context.Background(), duplicateName)
	require.ErrorIs(t, err, application.ErrNameTaken)
	require.Empty(t, quota.calls)
}

func TestService_DeleteApplication_ReturnsTheUnit(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "a"))
	s := newQuotaService(c, quota)

	// Act
	err := s.DeleteApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []quotaCall{{testProject, -1}}, quota.calls)
}

func TestService_DeleteApplication_StillSucceedsWhenTheReturnFails(t *testing.T) {
	// Arrange
	quota := &fakeQuota{failNegative: errors.New("project service down")}
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "a"))
	s := newQuotaService(c, quota)

	// Act
	err := s.DeleteApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert: the Application is gone, so the delete is not failed over bookkeeping.
	require.NoError(t, err)
	err = c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: "app-aaaaaaaaaa"}, &paasv1beta1.Application{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestService_DeleteApplication_ReturnsNothingForAnUnknownApplication(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	s := newQuotaService(newClient(t, readyEnvironment(testProject)), quota)

	// Act
	err := s.DeleteApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.ErrorIs(t, err, application.ErrApplicationNotFound)
	require.Empty(t, quota.calls)
}

func TestEnvironmentDeleter_ReturnsTheUnitsOfTheApplicationsItTakesDown(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	apps := []client.Object{environmentCRD("e1", "p1"), applicationIn("e1", "p1", "app-aaaaaaaaaa"), applicationIn("e1", "p1", "app-bbbbbbbbbb"), applicationIn("e2", "p1", "app-cccccccccc")}
	d := application.NewEnvironmentDeleter(environmentFakeClient(t, apps...), application.WithEnvironmentQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert: only e1's two Applications, not e2's.
	require.NoError(t, err)
	require.Equal(t, []quotaCall{{"p1", -2}}, quota.calls)
}

func TestEnvironmentDeleter_ReturnsNothingForAnEnvironmentWithoutApplications(t *testing.T) {
	// Arrange
	quota := &fakeQuota{}
	d := application.NewEnvironmentDeleter(environmentFakeClient(t, environmentCRD("e1", "p1")), application.WithEnvironmentQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.calls)
}

func TestEnvironmentDeleter_DoesNotReturnTwiceWhenRetriedWhileTheCRDIsTerminating(t *testing.T) {
	// Arrange: the CRD is already being deleted (a finalizer holds it), which
	// means an earlier attempt took the Applications down and returned them.
	quota := &fakeQuota{}
	env := environmentCRD("e1", "p1")
	env.Finalizers = []string{"paas.dev/test"}
	c := environmentFakeClient(t, env, applicationIn("e1", "p1", "app-aaaaaaaaaa"))
	require.NoError(t, c.Delete(context.Background(), env))
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.calls)
}

func TestEnvironmentDeleter_QuotaFailureDoesNotFailTheDelete(t *testing.T) {
	// Arrange
	quota := &fakeQuota{failNegative: errors.New("project service down")}
	c := environmentFakeClient(t, environmentCRD("e1", "p1"), applicationIn("e1", "p1", "app-aaaaaaaaaa"))
	d := application.NewEnvironmentDeleter(c, application.WithEnvironmentQuota(quota))

	// Act
	err := d.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	require.NoError(t, err)
}

// --- ProjectQuotaReserver ---

type fakePlatformQuotaClient struct {
	req *projectv1.ReserveQuotaRequest
	err error
}

func (f *fakePlatformQuotaClient) ReserveQuota(_ context.Context, req *projectv1.ReserveQuotaRequest, _ ...grpc.CallOption) (*projectv1.ReserveQuotaResponse, error) {
	f.req = req
	return &projectv1.ReserveQuotaResponse{}, f.err
}

func TestProjectQuotaReserver_SendsTheApplicationKindAndDelta(t *testing.T) {
	// Arrange
	platform := &fakePlatformQuotaClient{}
	r := application.NewProjectQuotaReserver(platform)

	// Act
	err := r.ReserveApplications(context.Background(), testProject, -3)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, platform.req.GetProjectId())
	require.Equal(t, "application", platform.req.GetKind())
	require.Equal(t, int32(-3), platform.req.GetDelta())
}

func TestProjectQuotaReserver_MapsResourceExhaustedToErrQuotaExceeded(t *testing.T) {
	// Arrange
	platform := &fakePlatformQuotaClient{err: status.Error(codes.ResourceExhausted, "full")}
	r := application.NewProjectQuotaReserver(platform)

	// Act
	err := r.ReserveApplications(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, application.ErrQuotaExceeded)
}

func TestProjectQuotaReserver_MapsFailedPreconditionToErrProjectNotActive(t *testing.T) {
	// Arrange
	platform := &fakePlatformQuotaClient{err: status.Error(codes.FailedPrecondition, "invalid state")}
	r := application.NewProjectQuotaReserver(platform)

	// Act
	err := r.ReserveApplications(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, application.ErrProjectNotActive)
}

func TestProjectQuotaReserver_PassesOtherFailuresThrough(t *testing.T) {
	// Arrange
	boom := errors.New("unreachable")
	r := application.NewProjectQuotaReserver(&fakePlatformQuotaClient{err: boom})

	// Act
	err := r.ReserveApplications(context.Background(), testProject, 1)

	// Assert
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, application.ErrQuotaExceeded)
}

// --- helpers ---

func applicationIn(envID, projectID, name string) *paasv1beta1.Application {
	app := existingApplication(name, name)
	app.Namespace = paasv1beta1.NamespaceName(envID)
	app.Labels[paasv1beta1.LabelProjectID] = projectID
	return app
}

func interceptedClient(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.Client {
	t.Helper()
	base := newClient(t, objs...)
	scheme := base.Scheme()
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Application{}).
		WithInterceptorFuncs(funcs).Build()
}
