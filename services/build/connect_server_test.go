package build_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeBuildOps records the calls the Connect handler forwards.
type fakeBuildOps struct {
	b    *paasv1beta1.Build
	list []paasv1beta1.Build
	next string
	err  error

	calls       int
	gotTrigger  build.TriggerInput
	gotProject  string
	gotEnv      string
	gotBuildID  string
	gotAppID    string
	gotPageSize int
	gotToken    string

	logs []byte
}

func (f *fakeBuildOps) TriggerBuild(_ context.Context, in build.TriggerInput) (*paasv1beta1.Build, error) {
	f.calls++
	f.gotTrigger = in
	return f.b, f.err
}

func (f *fakeBuildOps) FollowBuildLogs(_ context.Context, projectID, envID, buildID string, send func([]byte) error) error {
	f.calls++
	f.gotProject, f.gotEnv, f.gotBuildID = projectID, envID, buildID
	if f.err != nil {
		return f.err
	}
	return send(f.logs)
}

func (f *fakeBuildOps) GetBuild(_ context.Context, projectID, envID, buildID string) (*paasv1beta1.Build, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotBuildID = projectID, envID, buildID
	return f.b, f.err
}

func (f *fakeBuildOps) CancelBuild(_ context.Context, projectID, envID, buildID string) (*paasv1beta1.Build, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotBuildID = projectID, envID, buildID
	return f.b, f.err
}

func (f *fakeBuildOps) GetBuildLogs(_ context.Context, projectID, envID, buildID string) ([]byte, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotBuildID = projectID, envID, buildID
	return f.logs, f.err
}

func (f *fakeBuildOps) ListBuilds(_ context.Context, projectID, envID, appID string, pageSize int, token string) ([]paasv1beta1.Build, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotAppID, f.gotPageSize, f.gotToken = projectID, envID, appID, pageSize, token
	return f.list, f.next, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleBuild() *paasv1beta1.Build {
	b := existingBuild("bld-aaaaaaaaaa", testAppID)
	b.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0))
	b.Spec.TimeoutSeconds = 600
	start, done := metav1.NewTime(time.Unix(7100, 0)), metav1.NewTime(time.Unix(7200, 0))
	b.Status = paasv1beta1.BuildStatus{
		Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: "reg/p/web@sha256:abc", ResolvedCommit: "deadbeef", LogsRef: "logs/x",
		StartTime: &start, CompletionTime: &done,
		Conditions: []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Done", Message: "ok"}},
	}
	return b
}

func TestServer_TriggerBuild_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := build.NewServer(ops, authz)

	// Act
	resp, err := s.TriggerBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: testAppID, DestinationRepository: "web",
		Source:  &buildv1.BuildSource{Source: &buildv1.BuildSource_Git{Git: &buildv1.GitSource{Url: "https://example.com/r.git", Ref: "main", CredentialRef: "cred-1", ContextDir: "services/api", DockerfilePath: "deploy/Dockerfile"}}},
		Builder: buildv1.Builder_BUILDER_BUILDPACKS, TimeoutSeconds: 600,
	})))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, "build.builds.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	require.Equal(t, build.TriggerInput{
		ProjectID: testProject, EnvironmentID: testEnvID, ApplicationID: testAppID, DestinationRepository: "web",
		Source:  paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: "https://example.com/r.git", Ref: "main", CredentialRef: "cred-1", ContextDir: "services/api", DockerfilePath: "deploy/Dockerfile"}},
		Builder: paasv1beta1.BuilderBuildpacks, TimeoutSeconds: 600,
	}, ops.gotTrigger)
	// Assert: response side
	got := resp
	require.Equal(t, "bld-aaaaaaaaaa", got.GetBuildId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, testAppID, got.GetApplicationId())
	require.Equal(t, "web", got.GetDestinationRepository())
	require.Equal(t, "https://example.com/r.git", got.GetSource().GetGit().GetUrl())
	require.Equal(t, buildv1.Builder_BUILDER_BUILDPACKS, got.GetBuilder())
	require.Equal(t, int32(600), got.GetTimeoutSeconds())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, got.GetStatus().GetPhase())
	require.Equal(t, "reg/p/web@sha256:abc", got.GetImageRef())
	require.Equal(t, "deadbeef", got.GetResolvedCommit())
	require.Equal(t, "logs/x", got.GetLogsRef())
	require.Equal(t, int64(7100), got.GetStartTime().GetSeconds())
	require.Equal(t, int64(7200), got.GetCompletionTime().GetSeconds())
	require.Equal(t, "Done", got.GetConditions()[0].GetReason())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
}

func TestServer_TriggerBuild_TranslatesTarballAndImageSources(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	_, err := s.TriggerBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject, Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_TarballObjectRef{TarballObjectRef: "b/o"}},
		Builder: buildv1.Builder_BUILDER_BUILDKIT,
	})))
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: "b/o"}, ops.gotTrigger.Source)
	require.Equal(t, paasv1beta1.BuilderBuildKit, ops.gotTrigger.Builder)

	_, err = s.TriggerBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject, Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: "r/x:1"}},
	})))
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: "r/x:1"}, ops.gotTrigger.Source)
	require.Empty(t, ops.gotTrigger.Builder)
}

func TestServer_TriggerBuild_MissingSourceIsInvalidArgument(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.TriggerBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.TriggerBuildRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_PendingPhaseIsReportedForABuildNotYetPickedUp(t *testing.T) {
	b := sampleBuild()
	b.Status = paasv1beta1.BuildStatus{}
	s := build.NewServer(&fakeBuildOps{b: b}, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resp.GetStatus().GetPhase())
	require.Equal(t, "Pending", resp.GetStatus().GetReason())
	require.Nil(t, resp.GetStartTime())
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*build.Server) error
	}{
		{"TriggerBuild", "build.builds.create", func(s *build.Server) error {
			_, err := s.TriggerBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.TriggerBuildRequest{ProjectId: testProject})))
			return err
		}},
		{"CancelBuild", "build.builds.cancel", func(s *build.Server) error {
			_, err := s.CancelBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.CancelBuildRequest{ProjectId: testProject})))
			return err
		}},
		{"GetBuild", "build.builds.read", func(s *build.Server) error {
			_, err := s.GetBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.GetBuildRequest{ProjectId: testProject})))
			return err
		}},
		{"GetBuildLogs", "build.builds.read", func(s *build.Server) error {
			_, err := s.GetBuildLogs(connecttest.WithRequest(t, ctx, withCaller(&buildv1.GetBuildLogsRequest{ProjectId: testProject})))
			return err
		}},
		{"ListBuilds", "build.builds.read", func(s *build.Server) error {
			_, err := s.ListBuilds(connecttest.WithRequest(t, ctx, withCaller(&buildv1.ListBuildsRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeBuildOps{b: sampleBuild()}
			authz := authztest.NewDenyAllPermissionChecker()

			err := tc.call(build.NewServer(ops, authz))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	_, err := build.NewServer(ops, authz).GetBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"build not found", build.ErrBuildNotFound, connect.CodeNotFound},
		{"environment not found", build.ErrEnvironmentNotFound, connect.CodeNotFound},
		{"application not found", build.ErrApplicationNotFound, connect.CodeNotFound},
		{"invalid argument", build.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"log not available", build.ErrLogNotFound, connect.CodeFailedPrecondition},
		{"logs disabled", build.ErrLogsDisabled, connect.CodeUnimplemented},
		{"log storage unreachable", build.ErrLogStoreUnavailable, connect.CodeUnavailable},
		{"queue full", fmt.Errorf("%w: 20 unfinished builds (limit 20)", build.ErrBuildQueueFull), connect.CodeResourceExhausted},
		{"namespace not ready", &build.NamespaceNotReadyError{Reason: "Pending", Message: "waiting"}, connect.CodeUnavailable},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := build.NewServer(&fakeBuildOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			_, err := s.GetBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildRequest{ProjectId: testProject})))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_InternalErrorDoesNotLeakItsText(t *testing.T) {
	s := build.NewServer(&fakeBuildOps{err: errors.New("secret detail")}, authztest.NewAllowAllPermissionChecker())

	_, err := s.GetBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildRequest{ProjectId: testProject})))

	require.NotContains(t, err.Error(), "secret detail")
}

func TestServer_NamespaceNotReadyExplainsWhy(t *testing.T) {
	s := build.NewServer(&fakeBuildOps{err: &build.NamespaceNotReadyError{Reason: "Pending", Message: "waiting"}}, authztest.NewAllowAllPermissionChecker())

	_, err := s.TriggerBuild(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject, Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: "r/x:1"}},
	})))

	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.Contains(t, err.Error(), "waiting")
}

func TestServer_GetAndListBuilds_TranslateRequests(t *testing.T) {
	ops := &fakeBuildOps{b: sampleBuild(), list: []paasv1beta1.Build{*sampleBuild()}, next: "tok"}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	_, err := s.GetBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.GetBuildRequest{ProjectId: testProject, EnvironmentId: testEnvID, BuildId: "bld-aaaaaaaaaa"})))
	require.NoError(t, err)
	require.Equal(t, []string{testProject, testEnvID, "bld-aaaaaaaaaa"}, []string{ops.gotProject, ops.gotEnv, ops.gotBuildID})

	resp, err := s.ListBuilds(connecttest.WithRequest(t, ctx, withCaller(&buildv1.ListBuildsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: testAppID, PageSize: 5, PageToken: "prev",
	})))
	require.NoError(t, err)
	require.Equal(t, testAppID, ops.gotAppID)
	require.Equal(t, 5, ops.gotPageSize)
	require.Equal(t, "prev", ops.gotToken)
	require.Len(t, resp.GetBuilds(), 1)
	require.Equal(t, "tok", resp.GetNextPageToken())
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

func triggerReq() *buildv1.TriggerBuildRequest {
	return withCaller(&buildv1.TriggerBuildRequest{
		ProjectId: testProject, EnvironmentId: testEnvID,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: "r/x:1"}},
	})
}

func TestServer_TriggerBuild_RecordsAuditEventInTheProjectScope(t *testing.T) {
	rec := &captureRecorder{}
	s := build.NewServer(&fakeBuildOps{b: sampleBuild()}, authztest.NewAllowAllPermissionChecker(), build.WithAuditRecorder(rec))

	_, err := s.TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerReq()))

	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "build.builds.create", e.Action)
	require.Equal(t, "build", e.ResourceType)
	require.Equal(t, "bld-aaaaaaaaaa", e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, "user-1", e.ActorID)
	require.Equal(t, auditlog.ActorUser, e.ActorType)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
	require.Equal(t, testEnvID, meta["environment_id"])
	require.Equal(t, testAppID, meta["application_id"])
	require.Equal(t, "Git", meta["source_type"])
	require.Equal(t, "web", meta["repository"])
}

func TestServer_DoesNotRecordAuditEventForFailedOrDeniedOperations(t *testing.T) {
	deniedRec, failedRec := &captureRecorder{}, &captureRecorder{}
	denied := build.NewServer(&fakeBuildOps{b: sampleBuild()}, authztest.NewDenyAllPermissionChecker(), build.WithAuditRecorder(deniedRec))
	failing := build.NewServer(&fakeBuildOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker(), build.WithAuditRecorder(failedRec))

	_, deniedErr := denied.TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerReq()))
	_, failedErr := failing.TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerReq()))

	require.Error(t, deniedErr)
	require.Error(t, failedErr)
	require.Empty(t, deniedRec.events)
	require.Empty(t, failedRec.events)
}

func TestServer_AuditMetadataBoundsCallerControlledRepository(t *testing.T) {
	b := sampleBuild()
	b.Spec.Destination.Repository = strings.Repeat("a", 500)
	rec := &captureRecorder{}
	s := build.NewServer(&fakeBuildOps{b: b}, authztest.NewAllowAllPermissionChecker(), build.WithAuditRecorder(rec))

	_, err := s.TriggerBuild(connecttest.WithRequest(t, context.Background(), triggerReq()))

	require.NoError(t, err)
	var meta struct {
		Repository string `json:"repository"`
	}
	require.NoError(t, json.Unmarshal([]byte(rec.events[0].Metadata), &meta))
	require.LessOrEqual(t, len(meta.Repository), 256)
}

func trustedRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

const (
	publisherRole  = "registry.repositories.publisher"
	tagCleanerRole = "registry.repositories.tagCleaner"
	envReaderRole  = "project.environments.reader"
)

// fakePublisherGranter records which roles build-admin asks IAM to grant to its
// service group, and answers each role with its own canned error.
type fakePublisherGranter struct {
	calls int
	// roles is every role asked for, in order; projects the matching project ids.
	roles    []string
	projects []string
	// errs maps a role name to the error IAM answers it with.
	errs map[string]error
}

func (f *fakePublisherGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.calls++
	f.roles = append(f.roles, in.GetRoleName())
	f.projects = append(f.projects, in.GetProjectId())
	if err := f.errs[in.GetRoleName()]; err != nil {
		return nil, err
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb-1", ProjectId: in.GetProjectId()}, nil
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsPublisherTagCleanerAndEnvironmentReaderRoles(t *testing.T) {
	// Arrange: build-controller pushes (publisher), deletes the tag its Build pushed
	// (tagCleaner), and finds an Environment's workload cluster (ADR-0097).
	granter := &fakePublisherGranter{}

	// Act
	_, err := build.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{publisherRole, tagCleanerRole, envReaderRole}, granter.roles)
	require.Equal(t, []string{testProject, testProject, testProject}, granter.projects)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_GrantsTheOtherRolesEvenWhenOneIsAlreadyGranted(t *testing.T) {
	// Arrange: a project enabled before a role existed has only the older bindings.
	for _, already := range []string{publisherRole, tagCleanerRole, envReaderRole} {
		t.Run(already, func(t *testing.T) {
			granter := &fakePublisherGranter{errs: map[string]error{already: status.Error(codes.AlreadyExists, "exists")}}

			// Act
			_, err := build.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

			// Assert
			require.NoError(t, err)
			require.Len(t, granter.roles, 3)
		})
	}
}

func TestServiceOperatorServer_OnProjectServiceEnabled_IsIdempotentWhenEverythingIsAlreadyGranted(t *testing.T) {
	// Arrange: re-enabling a service must not fail because the RoleBindings already exist.
	exists := status.Error(codes.AlreadyExists, "exists")
	granter := &fakePublisherGranter{errs: map[string]error{publisherRole: exists, tagCleanerRole: exists, envReaderRole: exists}}

	// Act
	_, err := build.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenAnyGrantFails(t *testing.T) {
	for _, failing := range []string{publisherRole, tagCleanerRole, envReaderRole} {
		t.Run(failing, func(t *testing.T) {
			// Arrange
			granter := &fakePublisherGranter{errs: map[string]error{failing: errors.New("iam down")}}

			// Act
			_, err := build.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

			// Assert: Project Service rolls the enablement back on this error.
			require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
		})
	}
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsExplicitlyWithoutGranter(t *testing.T) {
	// Act
	_, err := build.NewServiceOperatorServer(nil).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	// Assert: a silent success would leave build-controller unable to push.
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresEveryRoleItGrants(t *testing.T) {
	// Act
	resp, err := build.NewServiceOperatorServer(nil).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert: IAM rejects a grant of a role the service did not declare (ADR-0098).
	require.NoError(t, err)
	require.ElementsMatch(t, []string{publisherRole, tagCleanerRole, envReaderRole}, resp.GetLifecycle().GetGrantableRoles())
}

func TestServiceOperatorServer_OnProjectServiceEnabled_DoesNotGrantForUntrustedCaller(t *testing.T) {
	// Arrange
	granter := &fakePublisherGranter{}
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := build.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, granter.calls)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SucceedsForTrustedCaller(t *testing.T) {
	_, err := build.NewServiceOperatorServer(&fakePublisherGranter{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject})))

	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: testProject}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	_, err := build.NewServiceOperatorServer(&fakePublisherGranter{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RejectsEmptyProjectID(t *testing.T) {
	_, err := build.NewServiceOperatorServer(&fakePublisherGranter{}).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionSpecsAndOptInLifecycle(t *testing.T) {
	resp, err := build.NewServiceOperatorServer(&fakePublisherGranter{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	require.Equal(t, map[string]serviceoperatorv1.PermissionTier{
		build.PermissionBuildsRead:           serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		build.PermissionBuildsCreate:         serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		build.PermissionBuildsCancel:         serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		build.PermissionNotificationsReceive: serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
	}, tiers)
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, resp.GetLifecycle().GetEnablement())
	require.NotEmpty(t, resp.GetLifecycle().GetDescription(), "the service must declare the description the Services page shows")
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresHardDependencyOnRegistry(t *testing.T) {
	resp, err := build.NewServiceOperatorServer(&fakePublisherGranter{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	deps := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range resp.GetLifecycle().GetDependsOn() {
		deps[d.GetServiceName()] = d.GetKind()
	}
	// OnProjectServiceEnabled self-grants registry's publisher and tagCleaner
	// roles, which exist in IAM only once registry is registered.
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, deps["registry"])
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, deps["iam"])
	// Build creates its Environment; Application's OnProjectDeleted removes it even if Application was never enabled.
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_CLEANUP, deps["application"])
}

func TestServer_GetBuildLogsReturnsTheLogOfTheRequestedBuild(t *testing.T) {
	ops := &fakeBuildOps{logs: []byte("==> build <==\nok\n")}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetBuildLogs(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildLogsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, BuildId: "bld-aaaaaaaaaa",
	})))

	require.NoError(t, err)
	require.Equal(t, "==> build <==\nok\n", resp.GetContent())
	require.Equal(t, testProject, ops.gotProject)
	require.Equal(t, testEnvID, ops.gotEnv)
	require.Equal(t, "bld-aaaaaaaaaa", ops.gotBuildID)
}

func TestServer_GetBuildLogsReplacesInvalidUTF8(t *testing.T) {
	ops := &fakeBuildOps{logs: []byte("ok \xff\xfe done")}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetBuildLogs(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.GetBuildLogsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, BuildId: "bld-aaaaaaaaaa",
	})))

	require.NoError(t, err)
	require.Equal(t, "ok � done", resp.GetContent())
}

func TestServer_CancelBuild_ForwardsTheRequestAndMapsAFinishedBuildToFailedPrecondition(t *testing.T) {
	// Arrange
	ops := &fakeBuildOps{b: sampleBuild()}
	s := build.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	req := &buildv1.CancelBuildRequest{ProjectId: testProject, EnvironmentId: testEnvID, BuildId: "bld-aaaaaaaaaa"}

	// Act
	resp, err := s.CancelBuild(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "bld-aaaaaaaaaa", resp.GetBuildId())
	require.Equal(t, []string{testProject, testEnvID, "bld-aaaaaaaaaa"}, []string{ops.gotProject, ops.gotEnv, ops.gotBuildID})

	ops.err = build.ErrBuildFinished
	_, err = s.CancelBuild(connecttest.WithRequest(t, context.Background(), withCaller(req)))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
