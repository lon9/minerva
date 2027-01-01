package config_test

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
	"github.com/lon9/minerva/services/config"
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
	granter := &authztest.FakeRoleGranter{}

	_, err := config.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	require.NoError(t, err)
	require.Equal(t, 1, granter.Calls)
	require.Equal(t, "proj-1", granter.GotProjectID)
	require.Equal(t, svcoperator.EnvironmentReaderRole, granter.GotRole)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_IsIdempotentWhenAlreadyGranted(t *testing.T) {
	granter := &authztest.FakeRoleGranter{Err: status.Error(codes.AlreadyExists, "exists")}

	_, err := config.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	require.NoError(t, err)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_FailsWhenGrantFails(t *testing.T) {
	granter := &authztest.FakeRoleGranter{Err: errors.New("iam down")}

	_, err := config.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RejectsEmptyProjectID(t *testing.T) {
	granter := &authztest.FakeRoleGranter{}

	_, err := config.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, granter.Calls)
}

func TestServiceOperatorServer_OnProjectServiceEnabled_RequiresTrustedSystemService(t *testing.T) {
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	granter := &authztest.FakeRoleGranter{}

	_, err := config.NewServiceOperatorServer(granter).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, granter.Calls)
}

func TestServiceOperatorServer_UnconfiguredGranterFailsExplicitly(t *testing.T) {
	_, err := config.NewServiceOperatorServer(nil).OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsPermissionSpecsAndOptInLifecycleDependingOnApplication(t *testing.T) {
	resp, err := config.NewServiceOperatorServer(&authztest.FakeRoleGranter{}).DescribeCatalog(connecttest.WithRequest(t, context.Background(), trustedRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	require.NoError(t, err)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, resp.GetLifecycle().GetGrantableRoles(), "the service must declare the role it self-grants")
	tiers := map[string]serviceoperatorv1.PermissionTier{}
	for _, p := range resp.GetPermissions() {
		tiers[p.GetKey()] = p.GetTier()
	}
	// There is deliberately no permission that reads secret values.
	require.Equal(t, map[string]serviceoperatorv1.PermissionTier{
		config.PermissionConfigsRead:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		config.PermissionConfigsCreate: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		config.PermissionConfigsDelete: serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
	}, tiers)
	lifecycle := resp.GetLifecycle()
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, lifecycle.GetEnablement())
	require.NotEmpty(t, lifecycle.GetDescription(), "the service must declare the description the Services page shows")
	deps := map[string]serviceoperatorv1.ServiceDependency_Kind{}
	for _, d := range lifecycle.GetDependsOn() {
		deps[d.GetServiceName()] = d.GetKind()
	}
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, deps["application"])
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, deps["iam"])
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_SOFT, deps["database"], "database_refs make Database an optional dependency (ADR-0075)")
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_SOFT, deps["kv"], "kv_refs make KV an optional dependency (ADR-0075)")
}
