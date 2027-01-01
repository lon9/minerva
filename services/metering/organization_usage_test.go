package metering_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/metering"
)

type fakeRoles struct{ role string }

func (f fakeRoles) OrganizationRole(context.Context, string, string) (string, error) {
	return f.role, nil
}

func ownerUsageRequest() *meteringv1.GetOrganizationProjectUsageRequest {
	u := usageRequest()
	return &meteringv1.GetOrganizationProjectUsageRequest{
		OrganizationId: "org-1", ProjectId: u.ProjectId, StartTime: u.StartTime, EndTime: u.EndTime, Granularity: u.Granularity,
	}
}

func TestGetOrganizationProjectUsage(t *testing.T) {
	ctx := context.Background()
	t.Run("an owner reads the usage restricted to the organization", func(t *testing.T) {
		usage := &fakeUsage{}
		s := metering.NewServer(usage, authztest.NewDenyAllPermissionChecker(), metering.WithOrganizationRoles(fakeRoles{role: "owner"}))

		_, err := s.GetOrganizationProjectUsage(connecttest.WithRequest(t, ctx, withCaller(ownerUsageRequest())))

		require.NoError(t, err)
		require.Equal(t, "org-1", usage.got.OrganizationID)
		require.Equal(t, testProject, usage.got.ProjectID)
	})
	for _, role := range []string{"member", ""} {
		t.Run("role "+role+" is denied", func(t *testing.T) {
			usage := &fakeUsage{}
			s := metering.NewServer(usage, authztest.NewDenyAllPermissionChecker(), metering.WithOrganizationRoles(fakeRoles{role: role}))

			_, err := s.GetOrganizationProjectUsage(connecttest.WithRequest(t, ctx, withCaller(ownerUsageRequest())))

			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, usage.calls)
		})
	}
	t.Run("is unimplemented without the organization lookup", func(t *testing.T) {
		s := metering.NewServer(&fakeUsage{}, authztest.NewDenyAllPermissionChecker())

		_, err := s.GetOrganizationProjectUsage(connecttest.WithRequest(t, ctx, withCaller(ownerUsageRequest())))

		require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
	})
}
