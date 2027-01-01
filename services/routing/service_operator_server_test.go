package routing_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/routing"
)

type fakePurger struct {
	projectID string
	remaining int
	err       error
}

func (f *fakePurger) PurgeProject(_ context.Context, projectID string) (int, error) {
	f.projectID = projectID
	return f.remaining, f.err
}

func opRequest[T any](msg *T, trusted bool) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")
	if trusted {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalServiceName, "project")
	}
	return req
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsCallersThatAreNotTrustedSystemServices(t *testing.T) {
	// Arrange
	purger := &fakePurger{}
	srv := routing.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, purger)

	// Act
	_, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p"}, false)))

	// Assert
	require.Error(t, err)
	require.Empty(t, purger.projectID, "an untrusted caller must not trigger a purge")
}

func TestServiceOperatorServer_OnProjectDeleted_ReportsStatusFromThePurge(t *testing.T) {
	tests := map[string]struct {
		purger *fakePurger
		want   serviceoperatorv1.OnProjectDeletedResponse_Status
	}{
		"nothing left":   {&fakePurger{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE},
		"some remaining": {&fakePurger{remaining: 2}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS},
		"purge failed":   {&fakePurger{err: errors.New("boom")}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			srv := routing.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, tc.purger)

			// Act
			resp, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1"}, true)))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "p1", tc.purger.projectID)
		})
	}
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresPermissionsAndLifecycle(t *testing.T) {
	// Arrange
	srv := routing.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, &fakePurger{})

	// Act
	resp, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, true)))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetPermissions(), len(routing.AllPermissionKeys))
	lc := resp.GetLifecycle()
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lc.GetEnablement())
	require.NotEmpty(t, lc.GetDescription(), "the service must declare the description the Services page shows")
	require.True(t, lc.GetHandlesProjectDeletion())
	deps := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range lc.GetDependsOn() {
		deps[d.GetServiceName()] = d.GetKind()
	}
	require.Equal(t, map[string]serviceoperatorv1.ServiceDependency_Kind{
		"iam":         serviceoperatorv1.ServiceDependency_KIND_HARD,
		"application": serviceoperatorv1.ServiceDependency_KIND_HARD,
		"function":    serviceoperatorv1.ServiceDependency_KIND_SOFT, // custom domains may target a Function (ADR-0112); orders deletion only
	}, deps)
}

func TestServiceOperatorServer_DescribeCatalog_RejectsTenantCallers(t *testing.T) {
	// Arrange
	srv := routing.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, &fakePurger{})

	// Act
	_, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, false)))

	// Assert
	require.Error(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsProjectReaderRole(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}
	srv := routing.NewServiceOperatorServer(granter, &fakePurger{})

	// Act
	_, err := srv.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"}, true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1", granter.GotProjectID)
	require.Equal(t, []string{svcoperator.ProjectReaderRole}, granter.GotRoles)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenGrantFails(t *testing.T) {
	// Arrange
	srv := routing.NewServiceOperatorServer(&authztest.FakeRoleGranter{Err: errors.New("iam down")}, &fakePurger{})

	// Act
	_, err := srv.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"}, true)))

	// Assert
	require.Error(t, err)
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresTheRoleItGrants(t *testing.T) {
	// Arrange
	srv := routing.NewServiceOperatorServer(&authztest.FakeRoleGranter{}, &fakePurger{})

	// Act
	resp, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, true)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{svcoperator.ProjectReaderRole}, resp.GetLifecycle().GetGrantableRoles())
}

func (*fakePurger) PurgeTask(context.Context, string, string) (int, error) { return 0, nil }
