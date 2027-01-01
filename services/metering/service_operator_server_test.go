package metering_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/metering"
)

func describeCatalogAs(headers map[string]string) *serviceoperatorv1.DescribeCatalogRequest {
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

var (
	operatorHeaders = map[string]string{
		forwardauth.HeaderPrincipalType:     "user",
		forwardauth.HeaderPrincipalID:       "operator-1",
		forwardauth.HeaderPrincipalOperator: "true",
	}
	trustedSystemServiceHeaders = map[string]string{
		forwardauth.HeaderPrincipalType:                 "service_account",
		forwardauth.HeaderPrincipalID:                   "iam-sa",
		forwardauth.HeaderPrincipalTrustedSystemService: "true",
	}
)

func TestServiceOperatorServer_DescribeCatalog_DeniesCallersWithoutAPlatformStatusClaim(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			server := metering.NewServiceOperatorServer()

			// Act
			_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(tc.headers)))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServiceOperatorServer_DescribeCatalog_ReturnsTheUsageReadPermissionAtTheReaderTier(t *testing.T) {
	for name, headers := range map[string]map[string]string{"operator": operatorHeaders, "trusted system service": trustedSystemServiceHeaders} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			server := metering.NewServiceOperatorServer()

			// Act
			resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(headers)))

			// Assert
			require.NoError(t, err)
			require.Len(t, resp.GetPermissions(), 1)
			require.Equal(t, "metering.usage.read", resp.GetPermissions()[0].GetKey())
			require.Equal(t, serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER, resp.GetPermissions()[0].GetTier())
		})
	}
}

func TestServiceOperatorServer_DescribeCatalog_DeclaresALifecycleThatKeepsUsageAfterProjectDeletion(t *testing.T) {
	// Arrange
	server := metering.NewServiceOperatorServer()

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), describeCatalogAs(operatorHeaders)))

	// Assert
	require.NoError(t, err)
	lifecycle := resp.GetLifecycle()
	require.NotEmpty(t, lifecycle.GetDescription())
	require.Equal(t, serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON, lifecycle.GetEnablement())
	require.False(t, lifecycle.GetHandlesProjectDeletion(), "usage outlives the Project: it is the basis of billing")
	require.Empty(t, lifecycle.GetGrantableRoles(), "Metering has no per-project state and grants itself nothing")
	require.Len(t, lifecycle.GetDependsOn(), 1)
	require.Equal(t, "iam", lifecycle.GetDependsOn()[0].GetServiceName())
	require.Equal(t, serviceoperatorv1.ServiceDependency_KIND_HARD, lifecycle.GetDependsOn()[0].GetKind())
}

func TestServiceOperatorServer_ProjectHooksAreUnimplemented(t *testing.T) {
	// Arrange
	server := metering.NewServiceOperatorServer()

	// Act
	_, enabledErr := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), &serviceoperatorv1.OnProjectServiceEnabledRequest{}))
	_, deletedErr := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), &serviceoperatorv1.OnProjectDeletedRequest{}))

	// Assert
	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(enabledErr))
	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(deletedErr))
}
