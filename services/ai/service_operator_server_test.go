package ai_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/ai"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakePurger struct {
	projectID string
	err       error
}

func (f *fakePurger) PurgeProject(_ context.Context, projectID string) error {
	f.projectID = projectID
	return f.err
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

func TestPermissionSpecs_AssignTheDesignedTiers(t *testing.T) {
	// Arrange
	want := map[string]rbac.Tier{
		ai.PermissionCredentialsRead:   rbac.TierAdmin,
		ai.PermissionCredentialsCreate: rbac.TierAdmin,
		ai.PermissionCredentialsUpdate: rbac.TierAdmin,
		ai.PermissionCredentialsDelete: rbac.TierAdmin,
		ai.PermissionUse:               rbac.TierWriter,
		ai.PermissionUsageRead:         rbac.TierReader,
	}

	// Act
	got := map[string]rbac.Tier{}
	for _, spec := range ai.PermissionSpecs {
		got[spec.Key] = spec.Tier
	}

	// Assert
	require.Equal(t, want, got)
	require.ElementsMatch(t, ai.AllPermissionKeys, []string{
		ai.PermissionCredentialsRead, ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate, ai.PermissionCredentialsDelete,
		ai.PermissionUse, ai.PermissionUsageRead,
	})
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresPermissionsAndLifecycle(t *testing.T) {
	// Arrange
	srv := ai.NewServiceOperatorServer(&fakePurger{})

	// Act
	resp, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, true)))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetPermissions(), len(ai.AllPermissionKeys))
	lc := resp.GetLifecycle()
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lc.GetEnablement())
	require.NotEmpty(t, lc.GetDescription())
	require.True(t, lc.GetHandlesProjectDeletion(), "a deleted Project's sealed key must not outlive it")
	require.Len(t, lc.GetDependsOn(), 1)
	require.Equal(t, "iam", lc.GetDependsOn()[0].GetServiceName())
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, lc.GetDependsOn()[0].GetKind())
}

func TestServiceOperatorServer_DescribeCatalog_RejectsTenantCallers(t *testing.T) {
	// Arrange
	srv := ai.NewServiceOperatorServer(&fakePurger{})

	// Act
	_, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, false)))

	// Assert
	require.Error(t, err)
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsCallersThatAreNotTrustedSystemServices(t *testing.T) {
	// Arrange
	purger := &fakePurger{}
	srv := ai.NewServiceOperatorServer(purger)

	// Act
	_, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p"}, false)))

	// Assert
	require.Error(t, err)
	require.Empty(t, purger.projectID)
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	purger := &fakePurger{}
	srv := ai.NewServiceOperatorServer(purger)

	// Act
	_, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{}, true)))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Empty(t, purger.projectID)
}

func TestServiceOperatorServer_OnProjectDeleted_ReportsStatusFromThePurge(t *testing.T) {
	tests := map[string]struct {
		purger *fakePurger
		want   serviceoperatorv1.OnProjectDeletedResponse_Status
	}{
		"purged":       {&fakePurger{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE},
		"purge failed": {&fakePurger{err: errors.New("boom")}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			srv := ai.NewServiceOperatorServer(tc.purger)

			// Act
			resp, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1"}, true)))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "p1", tc.purger.projectID)
		})
	}
}

func TestServiceOperatorServer_OnProjectServiceEnabled_AcknowledgesTrustedCallersOnly(t *testing.T) {
	// Arrange
	srv := ai.NewServiceOperatorServer(&fakePurger{})

	// Act
	_, errTrusted := srv.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "p"}, true)))
	_, errTenant := srv.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "p"}, false)))

	// Assert
	require.NoError(t, errTrusted)
	require.Error(t, errTenant)
}
