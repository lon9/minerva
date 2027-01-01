package function_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/services/function"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/pubsub"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

func trustedRequest[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestServiceOperatorServer_OnProjectServiceEnabled_SelfGrantsEnvironmentReaderAndPubSubSubscriberRoles(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}
	s := function.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 2, granter.Calls)
	require.Equal(t, "proj-1", granter.GotProjectID)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole, pubsub.SubscriberRoleName}, granter.GotRoles,
		"the second role lets the trigger dispatcher list subscriptions and mint SUBSCRIBER credentials")
}

func TestServiceOperatorServer_OnProjectServiceEnabled_IsIdempotentWhenAlreadyGranted(t *testing.T) {
	// Arrange: re-enabling a service must not fail because the RoleBinding already exists.
	granter := &authztest.FakeRoleGranter{Err: status.Error(codes.AlreadyExists, "exists")}
	s := function.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenGrantFails(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{Err: errors.New("iam down")}
	s := function.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert: Project Service rolls the enablement back on this error.
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RejectsEmptyProjectID(t *testing.T) {
	// Arrange
	granter := &authztest.FakeRoleGranter{}

	// Act
	_, err := function.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{})))

	// Assert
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
	_, err := function.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, granter.Calls)
}

func TestServiceOperatorServer_UnconfiguredGranterFailsExplicitly(t *testing.T) {
	// Arrange: a nil granter must fail loudly, never report a silent success.
	s := function.NewServiceOperatorServer(nil)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionSpecsRolesAndOptInLifecycle(t *testing.T) {
	// Arrange
	s := function.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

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
		function.PermissionFunctionsRead:   reader,
		function.PermissionVersionsRead:    reader,
		function.PermissionFunctionsCreate: writer,
		function.PermissionFunctionsUpdate: writer,
		function.PermissionFunctionsDelete: writer,
		function.PermissionVersionsCreate:  writer,
		function.PermissionVersionsUpdate:  writer,
		function.PermissionSourceRead:      writer,
		function.PermissionInvoke:          writer,
	}, tiers)
	require.Len(t, resp.GetPredefinedRoles(), 1)
	require.Equal(t, function.InvokerRoleName, resp.GetPredefinedRoles()[0].GetName())
	require.Equal(t, []string{function.PermissionInvoke}, resp.GetPredefinedRoles()[0].GetPermissionKeys())
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresTheLifecycle(t *testing.T) {
	// Arrange
	s := function.NewServiceOperatorServer(&authztest.FakeRoleGranter{})

	// Act
	resp, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert: the self-granted role is declared, the feature is opt-in (ADR-0076), IAM is a
	// hard dependency, and nothing is cleaned up on Project deletion beyond Namespace
	// deletion, which Application's Environment deletion already performs.
	require.NoError(t, err)
	lifecycle := resp.GetLifecycle()
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole, pubsub.SubscriberRoleName}, lifecycle.GetGrantableRoles())
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lifecycle.GetEnablement())
	require.NotEmpty(t, lifecycle.GetDescription(), "the service must declare the description the Services page shows")
	require.False(t, lifecycle.GetHandlesProjectDeletion())
	deps := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range lifecycle.GetDependsOn() {
		deps[d.GetServiceName()] = d.GetKind()
	}
	require.Equal(t, map[string]serviceoperatorv1.ServiceDependency_Kind{
		"iam":         serviceoperatorv1.ServiceDependency_KIND_HARD,
		"pubsub":      serviceoperatorv1.ServiceDependency_KIND_HARD,    // the self-granted pubsub.subscriber role is only known to IAM once PubSub is registered
		"build":       serviceoperatorv1.ServiceDependency_KIND_SOFT,    // source-based Functions build via Build; image-only Functions do not need it
		"application": serviceoperatorv1.ServiceDependency_KIND_CLEANUP, // Function creates its Environment; Application's OnProjectDeleted removes it even if Application was never enabled
	}, deps)
}

func TestServiceOperatorServer_DescribeCatalog_RejectsAnOrdinaryUser(t *testing.T) {
	// Arrange
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := function.NewServiceOperatorServer(&authztest.FakeRoleGranter{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
