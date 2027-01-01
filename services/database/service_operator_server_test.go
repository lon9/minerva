package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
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

func (f *fakeProjectDeleter) DeleteProjectDatabases(_ context.Context, projectID string) (int, error) {
	f.gotProjectID = projectID
	return f.remaining, f.err
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsEnvironmentReader(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}
	s := database.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert: database-admin finds each Environment's workload cluster through Project Service.
	require.NoError(t, err)
	require.Equal(t, "proj-1", granter.GotProjectID)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, granter.GotRoles)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_IsIdempotentWhenAlreadyGranted(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{Err: status.Error(codes.AlreadyExists, "exists")}

	// Act
	_, err := database.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenGrantFails(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{Err: errors.New("iam down")}

	// Act
	_, err := database.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert: Project Service rolls the enablement back on this error.
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}

	// Act
	_, err := database.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, granter.Calls)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_UnconfiguredGranterFailsExplicitly(t *testing.T) {
	// Act
	_, err := database.NewServiceOperatorServer(nil).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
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
			s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithProjectDeleter(tc.deleter))

			// Act
			resp, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "p1", tc.deleter.gotProjectID)
		})
	}
}

func TestServiceOperatorServer_OnProjectDeleted_FailureCarriesTheReason(t *testing.T) {
	// Arrange
	deleter := &fakeProjectDeleter{err: errors.New("apiserver down")}
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithProjectDeleter(deleter))

	// Act
	resp, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

	// Assert
	require.NoError(t, err)
	require.Contains(t, resp.GetReason(), "apiserver down")
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsAnUntrustedCaller(t *testing.T) {
	// Arrange
	deleter := &fakeProjectDeleter{}
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithProjectDeleter(deleter))

	// Act
	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, deleter.gotProjectID, "no Database is touched for an untrusted caller")
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithProjectDeleter(&fakeProjectDeleter{}))

	// Act
	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectDeleted_FailsExplicitlyWhenNotConfigured(t *testing.T) {
	// Arrange: success here would let the Project be deleted with its Databases still running.
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	_, err := s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1", ClusterId: "c1"})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsThePermissionSpecsAndTheLifecycle(t *testing.T) {
	// Arrange
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	resp, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	require.NoError(t, err)
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	reader, writer := serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER
	require.Equal(t, map[string]serviceoperatorv1.PermissionTier{
		database.PermissionRead:   reader,
		database.PermissionCreate: writer, database.PermissionUpdate: writer, database.PermissionDelete: writer,
		database.PermissionCredentialsRead: writer, database.PermissionCredentialsRotate: writer, database.PermissionRestore: writer,
		database.PermissionStop: writer, database.PermissionStart: writer, database.PermissionBackupsCreate: writer,
	}, tiers)
	require.Empty(t, resp.GetPredefinedRoles())

	lifecycle := resp.GetLifecycle()
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, lifecycle.GetGrantableRoles())
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lifecycle.GetEnablement())
	require.True(t, lifecycle.GetHandlesProjectDeletion(), "Databases are stopped and removed on Project deletion")
	require.NotEmpty(t, lifecycle.GetDescription(), "the Services page shows the declared description")
	deps := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range lifecycle.GetDependsOn() {
		deps[d.GetServiceName()] = d.GetKind()
	}
	require.Equal(t, map[string]serviceoperatorv1.ServiceDependency_Kind{
		"iam":         serviceoperatorv1.ServiceDependency_KIND_HARD,
		"application": serviceoperatorv1.ServiceDependency_KIND_CLEANUP, // Database creates its Environment; Application's OnProjectDeleted removes it even if Application was never enabled
	}, deps)
}

func TestServiceOperatorServer_DescribeCatalog_RejectsAnOrdinaryUser(t *testing.T) {
	// Act
	_, err := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

type fakeEnvironmentDeleter struct {
	err                  error
	gotProject, gotEnvID string
}

func (f *fakeEnvironmentDeleter) DeleteEnvironmentDatabases(_ context.Context, projectID, environmentID string) error {
	f.gotProject, f.gotEnvID = projectID, environmentID
	return f.err
}

func TestServiceOperatorServer_OnEnvironmentDeleted_SettlesTheEnvironmentsDatabases(t *testing.T) {
	// Arrange
	deleter := &fakeEnvironmentDeleter{}
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithEnvironmentDeleter(deleter))

	// Act
	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "p1", deleter.gotProject)
	require.Equal(t, "e1", deleter.gotEnvID)
}

func TestServiceOperatorServer_OnEnvironmentDeleted_MapsErrorsToStatusCodes(t *testing.T) {
	tests := map[string]struct {
		err  error
		want connect.Code
	}{
		"protected database refuses":    {database.ErrEnvironmentHasProtectedDatabase, connect.CodeFailedPrecondition},
		"another project's environment": {envensure.ErrProjectMismatch, connect.CodeFailedPrecondition},
		"invalid argument":              {database.ErrInvalidArgument, connect.CodeInvalidArgument},
		"anything else is internal":     {errors.New("apiserver down"), connect.CodeInternal},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithEnvironmentDeleter(&fakeEnvironmentDeleter{err: tc.err}))

			_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1"})))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServiceOperatorServer_OnEnvironmentDeleted_RejectsAnUntrustedCaller(t *testing.T) {
	deleter := &fakeEnvironmentDeleter{}
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, database.WithEnvironmentDeleter(deleter))

	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1"})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, deleter.gotEnvID, "no Database is touched for an untrusted caller")
}

func TestServiceOperatorServer_OnEnvironmentDeleted_FailsExplicitlyWhenNotConfigured(t *testing.T) {
	// Success here would let the Environment go with its Databases unsettled.
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	_, err := s.OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1"})))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

// onProjectDeleted calls the operator RPC with a real deleter over clusters.
func onProjectDeleted(t *testing.T, clusters fakeClusters, clusterID string) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	t.Helper()
	s := database.NewServiceOperatorServer(&authztest.FakeRoleGranter{},
		database.WithProjectDeleter(database.NewProjectDatabaseDeleter(kubeclient.NewRouted(clusters))))
	return s.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectDeletedRequest{
		ProjectId: testProject, ClusterId: clusterID,
	})))
}

func TestServiceOperatorServer_OnProjectDeleted_AsksOnlyTheProjectsCluster(t *testing.T) {
	// Arrange: cluster a, which does not hold the Project, is down
	b := newClient(t, existingDatabase(1, "one"))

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
