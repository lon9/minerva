package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// These tests pin the automation widening of ADR-0023: every Operator-only
// RPC except the identity-and-trust ones also admits a trusted system service,
// so platform operations can be scripted with a service account (the SDK's
// client credentials). The excluded RPCs stay human-Operator-only.

func trustedCaller[T any](req *T) *T {
	return withTrustedServiceCallerHeaders(req, "sa-automation")
}

func TestPlatformServer_AutomationWidenedRPCs_AdmitATrustedSystemService(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		call func(s *admin.PlatformServer) error
	}{
		{"CreateInternalServiceAccount", func(s *admin.PlatformServer) error {
			_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.CreateInternalServiceAccountRequest{Name: "svc"})))
			return err
		}},
		{"ListInternalServiceAccounts", func(s *admin.PlatformServer) error {
			_, err := s.ListInternalServiceAccounts(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.ListInternalServiceAccountsRequest{})))
			return err
		}},
		{"ListProjectServiceAccounts", func(s *admin.PlatformServer) error {
			_, err := s.ListProjectServiceAccounts(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.ListProjectServiceAccountsRequest{})))
			return err
		}},
		{"ListAccessRequests", func(s *admin.PlatformServer) error {
			_, err := s.ListAccessRequests(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.ListPlatformAccessRequestsRequest{})))
			return err
		}},
		{"ListAllUsers", func(s *admin.PlatformServer) error {
			_, err := s.ListAllUsers(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.ListAllUsersRequest{})))
			return err
		}},
		{"ListTrustedSystemServices", func(s *admin.PlatformServer) error {
			_, err := s.ListTrustedSystemServices(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.ListTrustedSystemServicesRequest{})))
			return err
		}},
		{"RegisterPermission", func(s *admin.PlatformServer) error {
			_, err := s.RegisterPermission(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.RegisterPermissionRequest{})))
			return err
		}},
		{"RegisterPredefinedRole", func(s *admin.PlatformServer) error {
			_, err := s.RegisterPredefinedRole(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.RegisterPredefinedRoleRequest{})))
			return err
		}},
		{"InitializeServiceCatalog", func(s *admin.PlatformServer) error {
			_, err := s.InitializeServiceCatalog(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.InitializeServiceCatalogRequest{})))
			return err
		}},
		{"SeedIAMPermissions", func(s *admin.PlatformServer) error {
			_, err := s.SeedIAMPermissions(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.SeedIAMPermissionsRequest{})))
			return err
		}},
		{"ListIdentityProviders", func(s *admin.PlatformServer) error {
			_, err := s.ListIdentityProviders(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.ListIdentityProvidersRequest{})))
			return err
		}},
		{"CreateIdentityProvider", func(s *admin.PlatformServer) error {
			_, err := s.CreateIdentityProvider(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.CreateIdentityProviderRequest{})))
			return err
		}},
		{"UpdateIdentityProvider", func(s *admin.PlatformServer) error {
			_, err := s.UpdateIdentityProvider(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.UpdateIdentityProviderRequest{})))
			return err
		}},
		{"SetIdentityProviderEnabled", func(s *admin.PlatformServer) error {
			_, err := s.SetIdentityProviderEnabled(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.SetIdentityProviderEnabledRequest{})))
			return err
		}},
		{"DeleteIdentityProvider", func(s *admin.PlatformServer) error {
			_, err := s.DeleteIdentityProvider(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.DeleteIdentityProviderRequest{})))
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{})

			// Act
			err := tt.call(s)

			// Assert: what the handler does after the guard is its own business
			// (these requests are mostly empty); the guard must not refuse.
			var connectErr *connect.Error
			if errors.As(err, &connectErr) && connectErr.Code() == connect.CodePermissionDenied {
				t.Fatalf("%s denied a trusted system service: %v", tt.name, err)
			}
		})
	}
}

func TestPlatformServer_IdentityAndTrustRPCs_StayHumanOperatorOnly(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		call func(s *admin.PlatformServer) error
	}{
		{"GrantOperator", func(s *admin.PlatformServer) error {
			_, err := s.GrantOperator(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.GrantOperatorRequest{UserId: "u"})))
			return err
		}},
		{"RevokeOperator", func(s *admin.PlatformServer) error {
			_, err := s.RevokeOperator(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.RevokeOperatorRequest{UserId: "u"})))
			return err
		}},
		{"RegisterTrustedSystemService", func(s *admin.PlatformServer) error {
			_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.RegisterTrustedSystemServiceRequest{ServiceAccountId: "sa"})))
			return err
		}},
		{"RevokeTrustedSystemService", func(s *admin.PlatformServer) error {
			_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: "sa"})))
			return err
		}},
		{"RotateServiceAccountSecret", func(s *admin.PlatformServer) error {
			_, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.RotateServiceAccountSecretRequest{})))
			return err
		}},
		{"CreateAccessRequest", func(s *admin.PlatformServer) error {
			_, err := s.CreateAccessRequest(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.CreateAccessRequestRequest{})))
			return err
		}},
		{"WithdrawAccessRequest", func(s *admin.PlatformServer) error {
			_, err := s.WithdrawAccessRequest(connecttest.WithRequest(t, ctx, trustedCaller(&iamv1.WithdrawAccessRequestRequest{})))
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{})

			// Act
			err := tt.call(s)

			// Assert
			requireConnectCode(t, err, connect.CodePermissionDenied)
		})
	}
}
