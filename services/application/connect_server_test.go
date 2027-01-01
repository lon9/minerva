package application_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/pkg/kubeclient"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// fakeApplicationOps records the calls the Connect handler forwards.
type fakeApplicationOps struct {
	app  *paasv1beta1.Application
	list []paasv1beta1.Application
	next string
	err  error

	calls        int
	gotCreate    application.CreateInput
	gotUpdate    application.UpdateInput
	gotSuspend   *bool
	gotProject   string
	gotEnv       string
	gotAppID     string
	gotPageSize  int
	gotName      string
	gotToken     string
	secret       string
	autoActivate bool
}

func (f *fakeApplicationOps) CreateApplication(_ context.Context, in application.CreateInput) (*paasv1beta1.Application, error) {
	f.calls++
	f.gotCreate = in
	return f.app, f.err
}

func (f *fakeApplicationOps) GetApplication(_ context.Context, projectID, envID, appID string) (*paasv1beta1.Application, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotAppID = projectID, envID, appID
	return f.app, f.err
}

func (f *fakeApplicationOps) ListApplications(_ context.Context, projectID, envID, name string, pageSize int, token string) ([]paasv1beta1.Application, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotName, f.gotPageSize, f.gotToken = projectID, envID, name, pageSize, token
	return f.list, f.next, f.err
}

func (f *fakeApplicationOps) UpdateApplication(_ context.Context, in application.UpdateInput) (*paasv1beta1.Application, error) {
	f.calls++
	f.gotUpdate = in
	return f.app, f.err
}

func (f *fakeApplicationOps) SetApplicationSuspended(_ context.Context, projectID, envID, appID string, suspended bool) (*paasv1beta1.Application, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotAppID = projectID, envID, appID
	f.gotSuspend = &suspended
	return f.app, f.err
}

func (f *fakeApplicationOps) RotateWebhookSecret(_ context.Context, projectID, envID, appID string) (string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotAppID = projectID, envID, appID
	return f.secret, f.err
}

func (f *fakeApplicationOps) SetAutoActivate(_ context.Context, projectID, envID string, enabled bool) (bool, error) {
	f.calls++
	f.gotProject, f.gotEnv = projectID, envID
	f.autoActivate = enabled
	return enabled, f.err
}

func (f *fakeApplicationOps) GetAutoActivate(_ context.Context, projectID, envID string) (bool, error) {
	f.calls++
	f.gotProject, f.gotEnv = projectID, envID
	return f.autoActivate, f.err
}

func (f *fakeApplicationOps) DeleteApplication(_ context.Context, projectID, envID, appID string) error {
	f.calls++
	f.gotProject, f.gotEnv, f.gotAppID = projectID, envID, appID
	return f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleApplication() *paasv1beta1.Application {
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Labels[paasv1beta1.LabelEnvironmentID] = testEnvID
	app.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0))
	app.Spec.ActiveReleaseRef = "rel-aaaaaaaaaa"
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 4, Metric: paasv1beta1.ScalingMetricMemory, TargetUtilization: 60}
	app.Spec.Resources = &paasv1beta1.ResourceSpec{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")},
	}
	app.Status.CurrentReleaseRef = "rel-bbbbbbbbbb"
	app.Status.ReadyReplicas = 2
	app.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "AllReplicasReady", Message: "ok"}}
	return app
}

func TestServer_CreateApplication_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := application.NewServer(ops, authz)

	// Act
	resp, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "web",
		Scaling:   &applicationv1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 4, Metric: applicationv1.ScalingMetric_SCALING_METRIC_CPU, TargetUtilization: 70},
		Resources: &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{Cpu: "250m", Memory: "128Mi"}},
	})))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, "application.applications.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	require.Equal(t, application.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, DisplayName: "web",
		Scaling: &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 4, Metric: paasv1beta1.ScalingMetricCPU, TargetUtilization: 70},
		Resources: &paasv1beta1.ResourceSpec{Requests: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("128Mi"),
		}},
	}, normalize(ops.gotCreate))
	// Assert: response side
	got := resp
	require.Equal(t, "app-aaaaaaaaaa", got.GetApplicationId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, "web", got.GetDisplayName())
	require.Equal(t, applicationv1.ScalingMetric_SCALING_METRIC_MEMORY, got.GetScaling().GetMetric())
	require.Equal(t, "250m", got.GetResources().GetRequests().GetCpu())
	require.Equal(t, "512Mi", got.GetResources().GetLimits().GetMemory())
	require.Equal(t, "rel-aaaaaaaaaa", got.GetActiveReleaseRef())
	require.Equal(t, "rel-bbbbbbbbbb", got.GetCurrentReleaseRef())
	require.Equal(t, int32(2), got.GetReadyReplicas())
	require.Equal(t, "AllReplicasReady", got.GetConditions()[0].GetReason())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
}

// normalize makes resource.Quantity comparable (cached string forms differ).
func normalize(in application.CreateInput) application.CreateInput {
	if in.Resources != nil {
		for k, v := range in.Resources.Requests {
			in.Resources.Requests[k] = resource.MustParse(v.String())
		}
	}
	return in
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*application.Server) error
	}{
		{"CreateApplication", "application.applications.create", func(s *application.Server) error {
			_, err := s.CreateApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.CreateApplicationRequest{ProjectId: testProject, DisplayName: "x"})))
			return err
		}},
		{"GetApplication", "application.applications.read", func(s *application.Server) error {
			_, err := s.GetApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.GetApplicationRequest{ProjectId: testProject})))
			return err
		}},
		{"ListApplications", "application.applications.read", func(s *application.Server) error {
			_, err := s.ListApplications(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListApplicationsRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateApplication", "application.applications.update", func(s *application.Server) error {
			_, err := s.UpdateApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateApplicationRequest{ProjectId: testProject})))
			return err
		}},
		{"SuspendApplication", "application.applications.update", func(s *application.Server) error {
			_, err := s.SuspendApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.SuspendApplicationRequest{ProjectId: testProject})))
			return err
		}},
		{"ResumeApplication", "application.applications.update", func(s *application.Server) error {
			_, err := s.ResumeApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ResumeApplicationRequest{ProjectId: testProject})))
			return err
		}},
		{"DeleteApplication", "application.applications.delete", func(s *application.Server) error {
			_, err := s.DeleteApplication(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.DeleteApplicationRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeApplicationOps{app: sampleApplication()}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(application.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	// Act
	_, err := application.NewServer(ops, authz).GetApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetApplicationRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"application not found", application.ErrApplicationNotFound, connect.CodeNotFound},
		{"environment not found", envensure.ErrEnvironmentNotFound, connect.CodeNotFound},
		{"invalid argument", application.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"conflict", application.ErrConflict, connect.CodeAborted},
		{"namespace not ready", &envensure.NamespaceNotReadyError{Reason: "Pending", Message: "waiting"}, connect.CodeUnavailable},
		{"corrupted environment CRD", envensure.ErrProjectMismatch, connect.CodeInternal},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeApplicationOps{err: tc.err}
			s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetApplicationRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_CreateApplication_NamespaceNotReadyExplainsWhy(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{err: &envensure.NamespaceNotReadyError{Reason: "QuotaFailed", Message: "boom"}}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{ProjectId: testProject, DisplayName: "web"})))

	// Assert: the reason/message reach the caller so a stuck Orchestrator is diagnosable.
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.ErrorContains(t, err, "QuotaFailed")
	require.ErrorContains(t, err, "boom")
}

func TestServer_CreateApplication_RejectsUnparsableQuantity(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, DisplayName: "web",
		Resources: &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{Cpu: "lots"}},
	})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_ListApplications_TranslatesPagingAndItems(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{list: []paasv1beta1.Application{*sampleApplication()}, next: "tok-2"}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListApplications(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ListApplicationsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 10, PageToken: "tok-1", Name: "web",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [5]any{testProject, testEnvID, "web", 10, "tok-1"}, [5]any{ops.gotProject, ops.gotEnv, ops.gotName, ops.gotPageSize, ops.gotToken})
	require.Len(t, resp.GetApplications(), 1)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
}

func TestServer_UpdateApplication_ForwardsResourceMaskAndEtag(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	resource := &applicationv1.Application{DisplayName: "renamed", Etag: "42", Scaling: &applicationv1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 5}}

	// Act
	_, err := s.UpdateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.UpdateApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
		Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name", "scaling"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app-aaaaaaaaaa", ops.gotUpdate.ApplicationID)
	require.Equal(t, "renamed", ops.gotUpdate.Resource.GetDisplayName())
	require.Equal(t, "42", ops.gotUpdate.Resource.GetEtag())
	require.Equal(t, []string{"display_name", "scaling"}, ops.gotUpdate.UpdateMask.GetPaths())
}

func TestServer_UpdateApplication_MapsMaskImmutableAndEtagErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		want connect.Code
	}{
		"immutable field":  {fmt.Errorf("%w: name", fieldmask.ErrImmutable), connect.CodeFailedPrecondition},
		"etag mismatch":    {etag.ErrMismatch, connect.CodeAborted},
		"etag missing":     {etag.ErrRequired, connect.CodeInvalidArgument},
		"invalid argument": {application.ErrInvalidArgument, connect.CodeInvalidArgument},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := application.NewServer(&fakeApplicationOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.UpdateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.UpdateApplicationRequest{
				ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
			})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_SuspendAndResumeApplication_SetTheSuspendedFlagAndReturnTheApplication(t *testing.T) {
	// Arrange
	app := sampleApplication()
	app.Spec.Suspended = true
	ops := &fakeApplicationOps{app: app}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	suspendResp, errSuspend := s.SuspendApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.SuspendApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, errSuspend)
	require.Equal(t, [3]string{testProject, testEnvID, "app-aaaaaaaaaa"}, [3]string{ops.gotProject, ops.gotEnv, ops.gotAppID})
	require.True(t, *ops.gotSuspend)
	require.True(t, suspendResp.GetSuspended())

	// Act
	_, errResume := s.ResumeApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ResumeApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, errResume)
	require.False(t, *ops.gotSuspend)
}

func TestServer_DeleteApplication_TranslatesRequest(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.DeleteApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.DeleteApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, "app-aaaaaaaaaa"}, [3]string{ops.gotProject, ops.gotEnv, ops.gotAppID})
}

func TestServer_CreateApplication_PassesNameAndReturnsIt(t *testing.T) {
	// Arrange
	app := sampleApplication()
	app.Spec.Name = "myapp"
	ops := &fakeApplicationOps{app: app}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "web", Name: "myapp",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "myapp", ops.gotCreate.Name)
	require.Equal(t, "myapp", resp.GetName())
}

func TestServer_CreateApplication_MapsNameTakenToAlreadyExists(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{err: application.ErrNameTaken}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, DisplayName: "web", Name: "myapp",
	})))

	// Assert
	require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
}

func TestServer_CreateApplication_MapsQuotaExceededToResourceExhausted(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{err: application.ErrQuotaExceeded}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, DisplayName: "web", Name: "myapp",
	})))

	// Assert
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
}

func TestServer_CreateApplication_MapsProjectNotActiveToFailedPrecondition(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{err: application.ErrProjectNotActive}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, DisplayName: "web", Name: "myapp",
	})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.Contains(t, err.Error(), "undelete")
}

func TestServer_GetApplication_ReturnsTheDefaultHostnameRecordedInStatus(t *testing.T) {
	// Arrange
	app := sampleApplication()
	app.Status.Hostname = "myapp-1a2b3c.apps.example.com"
	ops := &fakeApplicationOps{app: app}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "myapp-1a2b3c.apps.example.com", resp.GetHostname())
}

func TestServer_GetApplication_ReturnsEmptyHostnameBeforeOrchestratorRecordsOne(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Empty(t, resp.GetHostname())
}

func TestServer_CreateApplication_PassesKindAndReturnsIt(t *testing.T) {
	cases := map[string]struct {
		in   applicationv1.ApplicationKind
		want paasv1beta1.ApplicationKind
		out  applicationv1.ApplicationKind
	}{
		"unspecified is left for the service to default": {applicationv1.ApplicationKind_APPLICATION_KIND_UNSPECIFIED, "", applicationv1.ApplicationKind_APPLICATION_KIND_WEB},
		"web":    {applicationv1.ApplicationKind_APPLICATION_KIND_WEB, paasv1beta1.ApplicationKindWeb, applicationv1.ApplicationKind_APPLICATION_KIND_WEB},
		"worker": {applicationv1.ApplicationKind_APPLICATION_KIND_WORKER, paasv1beta1.ApplicationKindWorker, applicationv1.ApplicationKind_APPLICATION_KIND_WORKER},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			app := sampleApplication()
			app.Spec.Kind = tc.want
			if tc.want == "" {
				app.Spec.Kind = paasv1beta1.ApplicationKindWeb
			}
			ops := &fakeApplicationOps{app: app}
			s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			// Act
			resp, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
				ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "w", Kind: tc.in,
			})))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, ops.gotCreate.Kind)
			require.Equal(t, tc.out, resp.GetKind())
		})
	}
}

func TestServer_GetApplication_ReturnsAutoBuild(t *testing.T) {
	// Arrange
	app := sampleApplication()
	app.Spec.AutoBuild = &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.com/a.git", Branch: "main"}
	s := application.NewServer(&fakeApplicationOps{app: app}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "main", resp.GetAutoBuild().GetBranch())
	require.True(t, resp.GetAutoBuild().GetEnabled())
}

func TestServer_RotateWebhookSecret_ReturnsTheSecretAndThePath(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{secret: "s3cret"}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.RotateWebhookSecret(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.RotateWebhookSecretRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "s3cret", resp.GetSecret())
	require.Equal(t, "/webhooks/git/default/app-aaaaaaaaaa", resp.GetWebhookPath())
	require.Equal(t, [3]string{testProject, testEnvID, "app-aaaaaaaaaa"}, [3]string{ops.gotProject, ops.gotEnv, ops.gotAppID})
}

func TestServer_RotateWebhookSecret_RequiresTheUpdatePermission(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{secret: "s3cret"}
	authz := authztest.NewDenyAllPermissionChecker()
	s := application.NewServer(ops, authz)

	// Act
	_, err := s.RotateWebhookSecret(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.RotateWebhookSecretRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
	require.Equal(t, "application.applications.update", authz.GotPermissionKey)
}

func TestServer_SetAutoActivate_ForwardsTheFlagAndReturnsTheStoredValue(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.SetAutoActivate(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.SetAutoActivateRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, AutoActivate: true,
	})))

	// Assert
	require.NoError(t, err)
	require.True(t, resp.GetAutoActivate())
	require.True(t, ops.autoActivate)
	require.Equal(t, [2]string{testProject, testEnvID}, [2]string{ops.gotProject, ops.gotEnv})
}

func TestServer_SetAutoActivate_RequiresTheUpdatePermission(t *testing.T) {
	// Arrange: it decides whether pushes reach production, so it is not a read.
	ops := &fakeApplicationOps{}
	authz := authztest.NewDenyAllPermissionChecker()
	s := application.NewServer(ops, authz)

	// Act
	_, err := s.SetAutoActivate(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.SetAutoActivateRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, AutoActivate: true,
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
	require.Equal(t, "application.applications.update", authz.GotPermissionKey)
}

func TestServer_GetAutoActivate_ReturnsTheStoredValueWithTheReadPermission(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{autoActivate: true}
	s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetAutoActivate(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetAutoActivateRequest{
		ProjectId: testProject, EnvironmentId: testEnvID,
	})))

	// Assert
	require.NoError(t, err)
	require.True(t, resp.GetAutoActivate())
	require.Equal(t, [2]string{testProject, testEnvID}, [2]string{ops.gotProject, ops.gotEnv})
}

func TestServer_GetAutoActivate_DeniedWithoutPermission(t *testing.T) {
	ops := &fakeApplicationOps{}
	s := application.NewServer(ops, authztest.NewDenyAllPermissionChecker())

	_, err := s.GetAutoActivate(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetAutoActivateRequest{
		ProjectId: testProject, EnvironmentId: testEnvID,
	})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_CreateApplication_TranslatesAccessAuth(t *testing.T) {
	cases := map[string]struct {
		in   applicationv1.ApplicationAuth
		want paasv1beta1.ApplicationAuth
	}{
		"unspecified is left for the service to default": {applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED, ""},
		"iam":    {applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM, paasv1beta1.ApplicationAuthIAM},
		"public": {applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC, paasv1beta1.ApplicationAuthPublic},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			ops := &fakeApplicationOps{app: sampleApplication()}
			s := application.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			// Act
			_, errCreate := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
				ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "w", AccessAuth: tc.in,
			})))

			// Assert
			require.NoError(t, errCreate)
			require.Equal(t, tc.want, ops.gotCreate.AccessAuth)
		})
	}
}

func TestServer_GetApplication_ReportsAccessAuthAndTreatsUnsetWebAsIAM(t *testing.T) {
	cases := map[string]struct {
		kind   paasv1beta1.ApplicationKind
		access *paasv1beta1.ApplicationAccess
		want   applicationv1.ApplicationAuth
	}{
		"web without settings is IAM": {paasv1beta1.ApplicationKindWeb, nil, applicationv1.ApplicationAuth_APPLICATION_AUTH_IAM},
		"web public":                  {paasv1beta1.ApplicationKindWeb, &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthPublic}, applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC},
		"worker is not exposed":       {paasv1beta1.ApplicationKindWorker, nil, applicationv1.ApplicationAuth_APPLICATION_AUTH_UNSPECIFIED},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			app := sampleApplication()
			app.Spec.Kind, app.Spec.Access = tc.kind, tc.access
			s := application.NewServer(&fakeApplicationOps{app: app}, authztest.NewAllowAllPermissionChecker())

			// Act
			resp, err := s.GetApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetApplicationRequest{
				ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
			})))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetAccessAuth())
		})
	}
}

// CF-22: the path names the workload cluster, so the receiver asks only it.
func TestServer_RotateWebhookSecret_PutsTheProjectsClusterInThePath(t *testing.T) {
	// Arrange
	s := application.NewServer(&fakeApplicationOps{secret: "s3cret"}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.RotateWebhookSecret(connecttest.WithRequest(t, kubeclient.WithCluster(context.Background(), "w1"), withCaller(&applicationv1.RotateWebhookSecretRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "/webhooks/git/w1/app-aaaaaaaaaa", resp.GetWebhookPath())
}
