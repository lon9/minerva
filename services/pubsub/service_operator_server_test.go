package pubsub_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/pubsub"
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
	srv := pubsub.NewServiceOperatorServer(purger)

	// Act
	_, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p"}, false)))

	// Assert
	require.Error(t, err)
	require.Empty(t, purger.projectID, "an untrusted caller must not trigger a purge")
}

func TestServiceOperatorServer_OnProjectDeleted_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	purger := &fakePurger{}
	srv := pubsub.NewServiceOperatorServer(purger)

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
		"nothing left":   {&fakePurger{}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE},
		"some remaining": {&fakePurger{remaining: 2}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS},
		"purge failed":   {&fakePurger{err: errors.New("boom")}, serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			srv := pubsub.NewServiceOperatorServer(tc.purger)

			// Act
			resp, err := srv.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "p1"}, true)))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.GetStatus())
			require.Equal(t, "p1", tc.purger.projectID)
		})
	}
}

func TestServiceOperatorServer_OnProjectServiceEnabled_AcknowledgesOnlyTrustedSystemServices(t *testing.T) {
	// Arrange
	srv := pubsub.NewServiceOperatorServer(&fakePurger{})

	// Act
	_, errTrusted := srv.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "p1"}, true)))
	_, errTenant := srv.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "p1"}, false)))

	// Assert
	require.NoError(t, errTrusted)
	require.Error(t, errTenant)
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresPermissionsAndLifecycle(t *testing.T) {
	// Arrange
	srv := pubsub.NewServiceOperatorServer(&fakePurger{})

	// Act
	resp, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, true)))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetPermissions(), len(pubsub.AllPermissionKeys))
	lc := resp.GetLifecycle()
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lc.GetEnablement())
	require.NotEmpty(t, lc.GetDescription(), "the service must declare the description the Services page shows")
	require.True(t, lc.GetHandlesProjectDeletion())
	require.Empty(t, lc.GetDependsOn(), "pubsub depends on no other service")
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresTheSubscriberRole(t *testing.T) {
	// Arrange
	srv := pubsub.NewServiceOperatorServer(&fakePurger{})

	// Act
	resp, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, true)))

	// Assert: the role carries just what a consumer needs. Function declares it
	// grantable, since the grantee check is against the granting service.
	require.NoError(t, err)
	require.Len(t, resp.GetPredefinedRoles(), 2)
	role := resp.GetPredefinedRoles()[0]
	require.Equal(t, pubsub.SubscriberRoleName, role.GetName())
	publisher := resp.GetPredefinedRoles()[1]
	require.Equal(t, pubsub.PublisherRoleName, publisher.GetName())
	require.ElementsMatch(t, []string{pubsub.PermissionTopicRead, pubsub.PermissionCredentialsIssuePublisher}, publisher.GetPermissionKeys(),
		"the publisher role mints PUBLISHER credentials only")
	require.ElementsMatch(t, []string{pubsub.PermissionTopicRead, pubsub.PermissionSubscriptionRead, pubsub.PermissionCredentialsIssueSubscriber}, role.GetPermissionKeys())
	require.NotContains(t, role.GetPermissionKeys(), pubsub.PermissionCredentialsIssuePublisher,
		"the subscriber role must not be able to mint publisher credentials")
}

func TestServiceOperatorServer_DescribeCatalog_RejectsTenantCallers(t *testing.T) {
	// Arrange
	srv := pubsub.NewServiceOperatorServer(&fakePurger{})

	// Act
	_, err := srv.DescribeCatalog(connecttest.WithRequest(t, context.Background(), opRequest(&serviceoperatorv1.DescribeCatalogRequest{}, false)))

	// Assert
	require.Error(t, err)
}

func (f *fakePurger) PurgeTask(context.Context, string, string) (int, error) { return 0, nil }
