package workloadobs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/svcoperator"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/workloadobs"
)

type fakeGranter struct {
	projects []string
	roles    []string
	err      error
}

func (f *fakeGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.projects = append(f.projects, in.GetProjectId())
	f.roles = append(f.roles, in.GetRoleName())
	return &iamv1.RoleBinding{}, f.err
}

func trusted[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestServiceOperator_enablingSelfGrantsTheEnvironmentReaderRole(t *testing.T) {
	// Arrange
	granter := &fakeGranter{}
	s := workloadobs.NewServiceOperatorServer(granter)

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trusted(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"proj-1"}, granter.projects)
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, granter.roles)
}

func TestServiceOperator_enablingFailsWhenTheGrantFailsSoProjectServiceRollsBack(t *testing.T) {
	// Arrange
	s := workloadobs.NewServiceOperatorServer(&fakeGranter{err: errors.New("iam down")})

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), trusted(&serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"})))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestServiceOperator_enablingRefusesACallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange
	granter := &fakeGranter{}
	s := workloadobs.NewServiceOperatorServer(granter)
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, granter.projects)
}

func TestServiceOperator_describeCatalogDeclaresTheTwoReaderPermissionsOptInWithNoDependencies(t *testing.T) {
	// Arrange
	s := workloadobs.NewServiceOperatorServer(&fakeGranter{})

	// Act
	resp, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), trusted(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	require.NoError(t, err)
	var keys []string
	for _, p := range resp.GetPermissions() {
		keys = append(keys, p.GetKey())
		require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER, p.GetTier())
	}
	require.ElementsMatch(t, []string{"workloadobs.logs.read", "workloadobs.metrics.read"}, keys)
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN, resp.GetLifecycle().GetEnablement())
	require.NotEmpty(t, resp.GetLifecycle().GetDescription(), "the service must declare the description the Services page shows")
	require.Empty(t, resp.GetLifecycle().GetDependsOn(), "decided 2026-10-03: no dependency, an empty workload just returns nothing")
	require.False(t, resp.GetLifecycle().GetHandlesProjectDeletion(), "logs expire on their own after 7 days")
	require.Equal(t, []string{svcoperator.EnvironmentReaderRole}, resp.GetLifecycle().GetGrantableRoles(), "the service must declare the role it self-grants")
}

func TestServiceOperator_describeCatalogRefusesAnOrdinaryUser(t *testing.T) {
	// Arrange
	s := workloadobs.NewServiceOperatorServer(&fakeGranter{})
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.DescribeCatalog(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
