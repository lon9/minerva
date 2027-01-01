package release_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/svcoperator"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/release"
)

// fakeReleaseOps records the calls the Connect handler forwards.
type fakeReleaseOps struct {
	r    *paasv1beta1.Release
	list []paasv1beta1.Release
	next string
	err  error

	calls       int
	gotCreate   release.CreateInput
	gotProject  string
	gotEnv      string
	gotReleased string
	gotAppID    string
	gotPageSize int
	gotToken    string
}

func (f *fakeReleaseOps) CreateRelease(_ context.Context, in release.CreateInput) (*paasv1beta1.Release, error) {
	f.calls++
	f.gotCreate = in
	return f.r, f.err
}

func (f *fakeReleaseOps) GetRelease(_ context.Context, projectID, envID, releaseID string) (*paasv1beta1.Release, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotReleased = projectID, envID, releaseID
	return f.r, f.err
}

func (f *fakeReleaseOps) ListReleases(_ context.Context, projectID, envID, appID string, pageSize int, token string) ([]paasv1beta1.Release, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotAppID, f.gotPageSize, f.gotToken = projectID, envID, appID, pageSize, token
	return f.list, f.next, f.err
}

func (f *fakeReleaseOps) PromoteRelease(_ context.Context, projectID, envID, releaseID string) (*paasv1beta1.Release, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotReleased = projectID, envID, releaseID
	return f.r, f.err
}

func (f *fakeReleaseOps) RollbackRelease(_ context.Context, projectID, envID, releaseID string) (*paasv1beta1.Release, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotReleased = projectID, envID, releaseID
	return f.r, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleRelease() *paasv1beta1.Release {
	r := existingRelease(testRelA, paasv1beta1.ReleasePhaseRollingOut)
	r.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0))
	r.Spec.ConfigRef = "cfg-1"
	r.Spec.Container = paasv1beta1.ContainerSpec{
		Port: 8080, Command: []string{"/app"}, Args: []string{"--x"},
		Env:            []paasv1beta1.EnvVar{{Name: "A", Value: "1"}},
		ReadinessProbe: &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP, Path: "/healthz", InitialDelaySeconds: 1, PeriodSeconds: 2, FailureThreshold: 3},
		LivenessProbe:  &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeExec, Command: []string{"true"}},
	}
	r.Spec.RolloutStrategy = paasv1beta1.RolloutStrategy{
		Type:        paasv1beta1.RolloutCanary,
		CanarySteps: []paasv1beta1.CanaryStep{{Weight: 10}, {Weight: 50}},
		Analysis:    &paasv1beta1.RolloutAnalysis{Enabled: true, Profile: "default"},
	}
	r.Status.TrafficPercentage = 10
	r.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionFalse, Reason: "RollingOut", Message: "step 1"}}
	return r
}

func createRequest() *releasev1.CreateReleaseRequest {
	return &releasev1.CreateReleaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: testAppID, BuildId: testBuildID, ConfigRef: "cfg-1",
		Container: &releasev1.Container{
			Port: 8080, Command: []string{"/app"}, Args: []string{"--x"},
			Env:            []*releasev1.EnvVar{{Name: "A", Value: "1"}},
			ReadinessProbe: &releasev1.Probe{Type: releasev1.ProbeType_PROBE_TYPE_HTTP, Path: "/healthz", InitialDelaySeconds: 1, PeriodSeconds: 2, FailureThreshold: 3},
			LivenessProbe:  &releasev1.Probe{Type: releasev1.ProbeType_PROBE_TYPE_EXEC, Command: []string{"true"}},
		},
		RolloutStrategy: &releasev1.RolloutStrategy{
			Type:        releasev1.RolloutType_ROLLOUT_TYPE_CANARY,
			CanarySteps: []*releasev1.CanaryStep{{Weight: 10}, {Weight: 50}},
			Analysis:    &releasev1.RolloutAnalysis{Enabled: true, Profile: "default"},
		},
	}
}

func TestServer_CreateRelease_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeReleaseOps{r: sampleRelease()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := release.NewServer(ops, authz)

	// Act
	resp, err := s.CreateRelease(connecttest.WithRequest(t, context.Background(), withCaller(createRequest())))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, "release.releases.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	want := sampleRelease().Spec
	require.Equal(t, release.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, ApplicationID: testAppID, BuildID: testBuildID, ConfigRef: "cfg-1",
		Container: want.Container, RolloutStrategy: want.RolloutStrategy,
	}, ops.gotCreate)
	// Assert: response side
	got := resp
	require.Equal(t, testRelA, got.GetReleaseId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, testAppID, got.GetApplicationId())
	require.Equal(t, testBuildID, got.GetBuildId())
	require.Equal(t, "cfg-1", got.GetConfigRef())
	require.Equal(t, int32(8080), got.GetContainer().GetPort())
	require.Equal(t, []string{"/app"}, got.GetContainer().GetCommand())
	require.Equal(t, "A", got.GetContainer().GetEnv()[0].GetName())
	require.Equal(t, releasev1.ProbeType_PROBE_TYPE_HTTP, got.GetContainer().GetReadinessProbe().GetType())
	require.Equal(t, "/healthz", got.GetContainer().GetReadinessProbe().GetPath())
	require.Equal(t, int32(3), got.GetContainer().GetReadinessProbe().GetFailureThreshold())
	require.Equal(t, releasev1.ProbeType_PROBE_TYPE_EXEC, got.GetContainer().GetLivenessProbe().GetType())
	require.Equal(t, releasev1.RolloutType_ROLLOUT_TYPE_CANARY, got.GetRolloutStrategy().GetType())
	require.Equal(t, int32(50), got.GetRolloutStrategy().GetCanarySteps()[1].GetWeight())
	require.True(t, got.GetRolloutStrategy().GetAnalysis().GetEnabled())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, got.GetStatus().GetPhase())
	require.Equal(t, "RollingOut", got.GetStatus().GetReason())
	require.Equal(t, int32(10), got.GetTrafficPercentage())
	require.Equal(t, "RollingOut", got.GetConditions()[0].GetReason())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
}

func TestServer_CreateRelease_LeavesStrategyEmptyForTheServiceToDefault(t *testing.T) {
	ops := &fakeReleaseOps{r: sampleRelease()}
	s := release.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	req := createRequest()
	req.RolloutStrategy = nil

	_, err := s.CreateRelease(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	require.NoError(t, err)
	require.Empty(t, ops.gotCreate.RolloutStrategy.Type)
}

func TestServer_CreateRelease_RejectsUnsupportedEnums(t *testing.T) {
	ops := &fakeReleaseOps{r: sampleRelease()}
	s := release.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	req := createRequest()
	req.Container.ReadinessProbe.Type = releasev1.ProbeType_PROBE_TYPE_UNSPECIFIED

	_, err := s.CreateRelease(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_PhaseUnsetIsReportedAsPending(t *testing.T) {
	r := sampleRelease()
	r.Status = paasv1beta1.ReleaseStatus{}
	s := release.NewServer(&fakeReleaseOps{r: r}, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetRelease(connecttest.WithRequest(t, context.Background(), withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resp.GetStatus().GetPhase())
	require.Equal(t, "AwaitingPromotion", resp.GetStatus().GetReason())
}

func TestServer_PhasesMapToProto(t *testing.T) {
	cases := map[paasv1beta1.ReleasePhase]commonv1.ResourcePhase{
		paasv1beta1.ReleasePhaseActive:     commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
		paasv1beta1.ReleasePhaseSuperseded: commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED,
		paasv1beta1.ReleasePhaseFailed:     commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
	}
	for in, want := range cases {
		r := sampleRelease()
		r.Status.Phase = in
		s := release.NewServer(&fakeReleaseOps{r: r}, authztest.NewAllowAllPermissionChecker())

		resp, err := s.GetRelease(connecttest.WithRequest(t, context.Background(), withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))

		require.NoError(t, err)
		require.Equal(t, want, resp.GetStatus().GetPhase(), string(in))
	}
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*release.Server) error
	}{
		{"CreateRelease", "release.releases.create", func(s *release.Server) error {
			_, err := s.CreateRelease(connecttest.WithRequest(t, ctx, withCaller(createRequest())))
			return err
		}},
		{"GetRelease", "release.releases.read", func(s *release.Server) error {
			_, err := s.GetRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))
			return err
		}},
		{"ListReleases", "release.releases.read", func(s *release.Server) error {
			_, err := s.ListReleases(connecttest.WithRequest(t, ctx, withCaller(&releasev1.ListReleasesRequest{ProjectId: testProject})))
			return err
		}},
		{"PromoteRelease", "release.releases.update", func(s *release.Server) error {
			_, err := s.PromoteRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.PromoteReleaseRequest{ProjectId: testProject})))
			return err
		}},
		{"RollbackRelease", "release.releases.update", func(s *release.Server) error {
			_, err := s.RollbackRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.RollbackReleaseRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeReleaseOps{r: sampleRelease()}
			authz := authztest.NewDenyAllPermissionChecker()

			err := tc.call(release.NewServer(ops, authz))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	ops := &fakeReleaseOps{r: sampleRelease()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	_, err := release.NewServer(ops, authz).GetRelease(connecttest.WithRequest(t, context.Background(), withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"release not found", release.ErrReleaseNotFound, connect.CodeNotFound},
		{"environment not found", release.ErrEnvironmentNotFound, connect.CodeNotFound},
		{"application not found", release.ErrApplicationNotFound, connect.CodeNotFound},
		{"build not found", release.ErrBuildNotFound, connect.CodeNotFound},
		{"invalid argument", release.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"build not succeeded", release.ErrBuildNotSucceeded, connect.CodeFailedPrecondition},
		{"not promotable", release.ErrReleaseNotPromotable, connect.CodeFailedPrecondition},
		{"not rollbackable", release.ErrReleaseNotRollbackable, connect.CodeFailedPrecondition},
		{"rollout in progress", release.ErrRolloutInProgress, connect.CodeFailedPrecondition},
		{"namespace not ready", &release.NamespaceNotReadyError{Reason: "Pending", Message: "waiting"}, connect.CodeUnavailable},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := release.NewServer(&fakeReleaseOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			_, err := s.GetRelease(connecttest.WithRequest(t, context.Background(), withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_InternalErrorDoesNotLeakItsText(t *testing.T) {
	s := release.NewServer(&fakeReleaseOps{err: errors.New("secret detail")}, authztest.NewAllowAllPermissionChecker())

	_, err := s.GetRelease(connecttest.WithRequest(t, context.Background(), withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))

	require.NotContains(t, err.Error(), "secret detail")
}

func TestServer_GetListPromoteRollback_TranslateRequests(t *testing.T) {
	ops := &fakeReleaseOps{r: sampleRelease(), list: []paasv1beta1.Release{*sampleRelease()}, next: "tok"}
	s := release.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	_, err := s.GetRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, ReleaseId: testRelA})))
	require.NoError(t, err)
	require.Equal(t, []string{testProject, testEnvID, testRelA}, []string{ops.gotProject, ops.gotEnv, ops.gotReleased})

	resp, err := s.ListReleases(connecttest.WithRequest(t, ctx, withCaller(&releasev1.ListReleasesRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: testAppID, PageSize: 5, PageToken: "prev",
	})))
	require.NoError(t, err)
	require.Equal(t, testAppID, ops.gotAppID)
	require.Equal(t, 5, ops.gotPageSize)
	require.Equal(t, "prev", ops.gotToken)
	require.Len(t, resp.GetReleases(), 1)
	require.Equal(t, "tok", resp.GetNextPageToken())

	ops.gotReleased = ""
	_, err = s.PromoteRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.PromoteReleaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, ReleaseId: testRelB})))
	require.NoError(t, err)
	require.Equal(t, testRelB, ops.gotReleased)

	ops.gotReleased = ""
	_, err = s.RollbackRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.RollbackReleaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, ReleaseId: testRelA})))
	require.NoError(t, err)
	require.Equal(t, testRelA, ops.gotReleased)
}

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func TestServer_MutationsRecordAuditEventsInTheProjectScope(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		action string
		call   func(*release.Server) error
	}{
		{"create", "release.releases.create", func(s *release.Server) error {
			_, err := s.CreateRelease(connecttest.WithRequest(t, ctx, withCaller(createRequest())))
			return err
		}},
		{"promote", "release.releases.promote", func(s *release.Server) error {
			_, err := s.PromoteRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.PromoteReleaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, ReleaseId: testRelA})))
			return err
		}},
		{"rollback", "release.releases.rollback", func(s *release.Server) error {
			_, err := s.RollbackRelease(connecttest.WithRequest(t, ctx, withCaller(&releasev1.RollbackReleaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, ReleaseId: testRelA})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &captureRecorder{}
			s := release.NewServer(&fakeReleaseOps{r: sampleRelease()}, authztest.NewAllowAllPermissionChecker(), release.WithAuditRecorder(rec))

			require.NoError(t, tc.call(s))

			require.Len(t, rec.events, 1)
			e := rec.events[0]
			require.Equal(t, tc.action, e.Action)
			require.Equal(t, "release", e.ResourceType)
			require.Equal(t, testRelA, e.ResourceID)
			require.Equal(t, testProject, e.ProjectID)
			require.Equal(t, "user-1", e.ActorID)
			require.Equal(t, auditlog.ActorUser, e.ActorType)
			require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
			var meta map[string]any
			require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
			require.Equal(t, testEnvID, meta["environment_id"])
			require.Equal(t, testAppID, meta["application_id"])
			require.Equal(t, testBuildID, meta["build_id"])
			require.Equal(t, "Canary", meta["rollout_type"])
		})
	}
}

func TestServer_ReadsAreNotAudited(t *testing.T) {
	rec := &captureRecorder{}
	s := release.NewServer(&fakeReleaseOps{r: sampleRelease()}, authztest.NewAllowAllPermissionChecker(), release.WithAuditRecorder(rec))

	_, err := s.GetRelease(connecttest.WithRequest(t, context.Background(), withCaller(&releasev1.GetReleaseRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Empty(t, rec.events)
}

func TestServer_DoesNotRecordAuditEventForFailedOrDeniedOperations(t *testing.T) {
	deniedRec, failedRec := &captureRecorder{}, &captureRecorder{}
	denied := release.NewServer(&fakeReleaseOps{r: sampleRelease()}, authztest.NewDenyAllPermissionChecker(), release.WithAuditRecorder(deniedRec))
	failing := release.NewServer(&fakeReleaseOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker(), release.WithAuditRecorder(failedRec))

	_, deniedErr := denied.CreateRelease(connecttest.WithRequest(t, context.Background(), withCaller(createRequest())))
	_, failedErr := failing.CreateRelease(connecttest.WithRequest(t, context.Background(), withCaller(createRequest())))

	require.Error(t, deniedErr)
	require.Error(t, failedErr)
	require.Empty(t, deniedRec.events)
	require.Empty(t, failedRec.events)
}

func trustedRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsEnvironmentReaderRole(t *testing.T) {
	granter := &authztest.FakeRoleGranter{}

	_, err := release.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Equal(t, 1, granter.Calls)
	require.Equal(t, testProject, granter.GotProjectID)
	require.Equal(t, svcoperator.EnvironmentReaderRole, granter.GotRole)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenTheGrantFails(t *testing.T) {
	granter := &authztest.FakeRoleGranter{Err: errors.New("iam down")}

	_, err := release.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_WithoutAGranterFailsExplicitly(t *testing.T) {
	_, err := release.NewServiceOperatorServer(nil).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	_, err := release.NewServiceOperatorServer(&authztest.FakeRoleGranter{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RejectsEmptyProjectID(t *testing.T) {
	_, err := release.NewServiceOperatorServer(&authztest.FakeRoleGranter{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresApplicationAsACleanupDependency(t *testing.T) {
	resp, err := release.NewServiceOperatorServer(nil).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	deps := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range resp.GetLifecycle().GetDependsOn() {
		deps[d.GetServiceName()] = d.GetKind()
	}
	// Release creates its Environment; Application's OnProjectDeleted removes it even if Application was never enabled.
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_CLEANUP, deps["application"])
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionSpecsAndOptInLifecycle(t *testing.T) {
	resp, err := release.NewServiceOperatorServer(nil).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, resp.GetLifecycle().GetGrantableRoles(), "the service must declare the role it self-grants")
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	require.Equal(t, map[string]serviceoperatorv1.PermissionTier{
		release.PermissionReleasesRead:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		release.PermissionReleasesCreate: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		release.PermissionReleasesUpdate: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
	}, tiers)
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, resp.GetLifecycle().GetEnablement())
	require.NotEmpty(t, resp.GetLifecycle().GetDescription(), "the service must declare the description the Services page shows")
}

func TestServer_CreateRelease_SurfacesTheDiagnosedReasonWhileRollingOut(t *testing.T) {
	// Arrange
	r := sampleRelease()
	r.Status.Conditions = []metav1.Condition{{
		Type: "Ready", Status: metav1.ConditionFalse,
		Reason: "NonRootRequired", Message: "the image runs as root",
	}}
	s := release.NewServer(&fakeReleaseOps{r: r}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateRelease(connecttest.WithRequest(t, context.Background(), withCaller(createRequest())))

	// Assert
	require.NoError(t, err)
	got := resp.GetStatus()
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, got.GetPhase())
	require.Equal(t, "NonRootRequired", got.GetReason())
	require.Equal(t, "the image runs as root", got.GetMessage())
}
