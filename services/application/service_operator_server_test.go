package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/authztest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func trustedRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsEnvironmentReaderRole(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}
	s := application.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1, granter.Calls)
	require.Equal(t, "proj-1", granter.GotProjectID)
	require.Equal(t, svcoperator.EnvironmentReaderRole, granter.GotRole)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_IsIdempotentWhenAlreadyGranted(t *testing.T) {
	// Arrange: re-enabling a service must not fail because the RoleBinding already exists.
	granter := &authztest.FakeRoleGranter{Err: status.Error(codes.AlreadyExists, "exists")}
	s := application.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenGrantFails(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{Err: errors.New("iam down")}
	s := application.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert: Project Service rolls the enablement back on this error.
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RejectsEmptyProjectID(t *testing.T) {
	granter := &authztest.FakeRoleGranter{}

	_, err := application.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, granter.Calls)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	// Arrange: an ordinary user, not a trusted system service.
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	granter := &authztest.FakeRoleGranter{}

	// Act
	_, err := application.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, granter.Calls)
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionSpecsAndOptInLifecycle(t *testing.T) {
	// Arrange
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	resp, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, resp.GetLifecycle().GetGrantableRoles(), "the service must declare the role it self-grants")
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	require.Equal(t, map[string]serviceoperatorv1.PermissionTier{
		application.PermissionApplicationsRead:     serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		application.PermissionApplicationsCreate:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionApplicationsUpdate:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionApplicationsDelete:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionGitCredentialsRead:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		application.PermissionGitCredentialsCreate: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionGitCredentialsDelete: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionJobsRead:             serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		application.PermissionJobsCreate:           serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionJobsUpdate:           serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionJobsRun:              serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionJobsDelete:           serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionVolumesRead:          serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		application.PermissionVolumesCreate:        serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionVolumesUpdate:        serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionVolumesDelete:        serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionVolumesMount:         serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		application.PermissionInvoke:               serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		// The Orchestrator sends the rollout, Function and Database events, so its key is the one
		// notification-worker's fan-out checks for them.
		application.PermissionOrchestratorNotificationsReceive: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
	}, tiers)
	require.Len(t, resp.GetPredefinedRoles(), 1)
	require.Equal(t, application.InvokerRoleName, resp.GetPredefinedRoles()[0].GetName())
	require.Equal(t, []string{application.PermissionInvoke}, resp.GetPredefinedRoles()[0].GetPermissionKeys())
	// Applications are a workload feature: opt-in per project (ADR-0076).
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, resp.GetLifecycle().GetEnablement())
	require.NotEmpty(t, resp.GetLifecycle().GetDescription(), "the service must declare the description the Services page shows")
}

func TestServiceOperatorServer_UnconfiguredGranterFailsExplicitly(t *testing.T) {
	// Arrange: a nil granter must fail loudly, never report a silent success.
	s := application.NewServiceOperatorServer(nil)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

type fakeEnvironmentDeleter struct {
	err                            error
	calls                          int
	gotProjectID, gotEnvironmentID string
}

func (f *fakeEnvironmentDeleter) DeleteEnvironment(_ context.Context, projectID, environmentID string) error {
	f.calls++
	f.gotProjectID, f.gotEnvironmentID = projectID, environmentID
	return f.err
}

func TestServiceOperatorServer_OnEnvironmentDeleted_DeletesTheEnvironment(t *testing.T) {
	deleter := &fakeEnvironmentDeleter{}
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithEnvironmentDeleter(deleter))

	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1", ClusterId: "c1"})))

	require.NoError(t, err)
	require.Equal(t, "p1", deleter.gotProjectID)
	require.Equal(t, "e1", deleter.gotEnvironmentID)
}

func TestServiceOperatorServer_OnEnvironmentDeleted_RejectsUntrustedCaller(t *testing.T) {
	deleter := &fakeEnvironmentDeleter{}
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithEnvironmentDeleter(deleter))

	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), &serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1", ClusterId: "c1"}))

	require.Error(t, err)
	require.Zero(t, deleter.calls)
}

func TestServiceOperatorServer_OnEnvironmentDeleted_MapsErrors(t *testing.T) {
	tests := map[string]struct {
		err  error
		want connect.Code
	}{
		"invalid argument":   {application.ErrInvalidArgument, connect.CodeInvalidArgument},
		"project mismatch":   {application.ErrEnvironmentProjectMismatch, connect.CodeFailedPrecondition},
		"protected database": {application.ErrEnvironmentHasProtectedDatabase, connect.CodeFailedPrecondition},
		"protected volume":   {application.ErrEnvironmentHasProtectedVolume, connect.CodeFailedPrecondition},
		"other":              {errors.New("apiserver down"), connect.CodeInternal},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithEnvironmentDeleter(&fakeEnvironmentDeleter{err: tc.err}))

			_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1", ClusterId: "c1"})))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServiceOperatorServer_OnEnvironmentDeleted_FailsExplicitlyWhenNotConfigured(t *testing.T) {
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1", ClusterId: "c1"})))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

type fakeProjectEnvironmentDeleter struct {
	gotProjectID string
	remaining    int
	err          error
}

func (f *fakeProjectEnvironmentDeleter) DeleteProjectEnvironments(_ context.Context, projectID string) (int, error) {
	f.gotProjectID = projectID
	return f.remaining, f.err
}

func TestServiceOperatorServer_OnProjectDeleted_ReportsProgress(t *testing.T) {
	tests := map[string]struct {
		deleter *fakeProjectEnvironmentDeleter
		want    serviceoperatorv1.OnProjectDeletedResponse_Status
	}{
		"done once nothing remains":     {&fakeProjectEnvironmentDeleter{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE},
		"in progress while terminating": {&fakeProjectEnvironmentDeleter{remaining: 2}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS},
		"failed when the delete fails":  {&fakeProjectEnvironmentDeleter{err: errors.New("apiserver down")}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithProjectDeleter(tc.deleter))

			resp, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "p1", tc.deleter.gotProjectID)
		})
	}
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsUntrustedCaller(t *testing.T) {
	deleter := &fakeProjectEnvironmentDeleter{}
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithProjectDeleter(deleter))

	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"}))

	require.Error(t, err)
	require.Empty(t, deleter.gotProjectID)
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsEmptyProjectID(t *testing.T) {
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithProjectDeleter(&fakeProjectEnvironmentDeleter{}))

	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectDeleted_FailsExplicitlyWhenNotConfigured(t *testing.T) {
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_HandlesProjectDeletionBeforeRegistryAndStorage(t *testing.T) {
	// Arrange
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	resp, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert: build-controller's finalizers delete registry tags while the
	// Namespace goes, so registry and storage must outlive this service's stage.
	require.NoError(t, err)
	lifecycle := resp.GetLifecycle()
	require.True(t, lifecycle.GetHandlesProjectDeletion())
	kinds := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, dep := range lifecycle.GetDependsOn() {
		kinds[dep.GetServiceName()] = dep.GetKind()
	}
	require.Equal(t, map[string]serviceoperatorv1.ServiceDependency_Kind{
		"iam":      serviceoperatorv1.ServiceDependency_KIND_HARD,
		"registry": serviceoperatorv1.ServiceDependency_KIND_SOFT,
		"storage":  serviceoperatorv1.ServiceDependency_KIND_SOFT,
	}, kinds)
}

type fakeInstallationUnlinker struct {
	gotProjectID string
	err          error
}

func (f *fakeInstallationUnlinker) UnlinkProject(_ context.Context, projectID string) error {
	f.gotProjectID = projectID
	return f.err
}

func TestServiceOperatorServer_OnProjectDeleted_UnlinksGitHubInstallationsOnceEnvironmentsAreGone(t *testing.T) {
	tests := map[string]struct {
		deleter  *fakeProjectEnvironmentDeleter
		unlinker *fakeInstallationUnlinker
		want     serviceoperatorv1.OnProjectDeletedResponse_Status
		unlinked bool
	}{
		"unlinks then done":           {&fakeProjectEnvironmentDeleter{}, &fakeInstallationUnlinker{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, true},
		"waits while Environments go": {&fakeProjectEnvironmentDeleter{remaining: 1}, &fakeInstallationUnlinker{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, false},
		"failed when unlink fails":    {&fakeProjectEnvironmentDeleter{}, &fakeInstallationUnlinker{err: errors.New("apiserver down")}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{},
				application.WithProjectDeleter(tc.deleter), application.WithGitHubInstallationUnlinker(tc.unlinker))

			resp, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			if tc.unlinked {
				require.Equal(t, "p1", tc.unlinker.gotProjectID)
			} else {
				require.Empty(t, tc.unlinker.gotProjectID)
			}
		})
	}
}

type fakeTaskPurger struct {
	remaining int
	err       error
	gotTask   string
}

func (f *fakeTaskPurger) PurgeTask(_ context.Context, _, taskID string) (int, error) {
	f.gotTask = taskID
	return f.remaining, f.err
}

func TestServiceOperatorServer_OnTaskClosed_RejectsUntrustedCaller(t *testing.T) {
	// Arrange
	purger := &fakeTaskPurger{}
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithTaskPurger(purger))

	// Act
	_, err := s.OnTaskClosed(connecttest.WithRequest(t, context.Background(), &serviceoperatorv1.OnTaskClosedRequest{ProjectId: "p1", TaskId: "t1", ClusterId: "c1"}))

	// Assert
	require.Error(t, err)
	require.Empty(t, purger.gotTask, "nothing is purged for an untrusted caller")
}

func TestServiceOperatorServer_OnTaskClosed_ReportsDoneInProgressAndRefusal(t *testing.T) {
	cases := map[string]struct {
		purger *fakeTaskPurger
		want   serviceoperatorv1.OnTaskClosedResponse_Status
	}{
		"done":        {&fakeTaskPurger{}, serviceoperatorv1.OnTaskClosedResponse_STATUS_DONE},
		"in progress": {&fakeTaskPurger{remaining: 1}, serviceoperatorv1.OnTaskClosedResponse_STATUS_IN_PROGRESS},
		"refused":     {&fakeTaskPurger{err: &svcoperator.TaskRefusal{Reason: "protected"}}, serviceoperatorv1.OnTaskClosedResponse_STATUS_FAILED},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, application.WithTaskPurger(tc.purger))

			// Act
			resp, err := s.OnTaskClosed(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnTaskClosedRequest{ProjectId: "p1", TaskId: "t1", ClusterId: "c1"})))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "t1", tc.purger.gotTask)
		})
	}
}

func TestServiceOperatorServer_OnTaskClosed_FailsWithoutAPurger(t *testing.T) {
	// Arrange
	s := application.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	_, err := s.OnTaskClosed(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnTaskClosedRequest{ProjectId: "p1", TaskId: "t1", ClusterId: "c1"})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
