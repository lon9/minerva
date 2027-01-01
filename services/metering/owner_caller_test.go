package metering_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/connecttest"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/metering"
)

func TestGetOrganizationProjectUsage_AServiceAccountIsNotAnOwner(t *testing.T) {
	usage := &fakeUsage{}
	s := metering.NewServer(usage, authztest.NewDenyAllPermissionChecker(), metering.WithOrganizationRoles(fakeRoles{role: "owner"}))
	req := ownerUsageRequest()
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")

	_, err := s.GetOrganizationProjectUsage(connecttest.WithRequest(t, context.Background(), req))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, usage.calls)
}
