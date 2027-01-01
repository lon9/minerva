package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// These tests pin ADR-0049 for PlatformServer: Operator / trusted system
// service status is decided from the caller's claims (the ForwardAuth
// headers) alone. PlatformServer has no registry lookup for either status
// to fall back on, so a caller without the claim is denied whatever the
// registry holds.

func requireConnectCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != want {
		t.Fatalf("err = %v, want a connect.Error with code %v", err, want)
	}
}

func TestPlatformServer_OperatorGuard_DeniesCallerWithoutOperatorClaimAndDoesNotAct(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.GrantOperator(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.GrantOperatorRequest{UserId: "user-2"})))

	// Assert
	requireConnectCode(t, err, connect.CodePermissionDenied)
	if operators.gotGrant != "" {
		t.Errorf("Grant called with %q, want no grant for a caller without the operator claim", operators.gotGrant)
	}
}

func TestPlatformServer_OperatorGuard_IgnoresOperatorHeaderOnAServiceAccount(t *testing.T) {
	// Arrange: only a user can be an Operator
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})
	req := &iamv1.GrantOperatorRequest{UserId: "user-2"}
	withServiceAccountCallerHeaders(req, "sa-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")

	// Act
	_, err := s.GrantOperator(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	requireConnectCode(t, err, connect.CodePermissionDenied)
}

func TestPlatformServer_WhoAmI_ReportsTheCallersOperatorClaim(t *testing.T) {
	tests := []struct {
		name         string
		asOperator   bool
		wantOperator bool
	}{
		{"operator claim present", true, true},
		{"operator claim absent", false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := newOperatorTestServer(&fakePlatformOperatorGuard{}, &fakeAccessRequestService{})
			req := &iamv1.WhoAmIRequest{}
			if tc.asOperator {
				withOperatorCallerHeaders(req)
			} else {
				withNonOperatorCallerHeaders(req)
			}

			// Act
			resp, err := s.WhoAmI(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if err != nil {
				t.Fatalf("WhoAmI: %v", err)
			}
			if resp.GetIsOperator() != tc.wantOperator {
				t.Errorf("IsOperator = %v, want %v", resp.GetIsOperator(), tc.wantOperator)
			}
		})
	}
}

func TestPlatformServer_GetTrustedSystemServiceByName_AllowsOperatorClaimOrTrustedClaimAndDeniesOthers(t *testing.T) {
	name := "project"
	registered := repo.TrustedSystemService{ServiceAccountID: "sa-1", ServiceName: &name}
	newReq := func() *iamv1.GetTrustedSystemServiceByNameRequest {
		return &iamv1.GetTrustedSystemServiceByNameRequest{ServiceName: name}
	}
	tests := []struct {
		name string
		req  *iamv1.GetTrustedSystemServiceByNameRequest
		want connect.Code // 0 means allowed
	}{
		{"operator claim", withOperatorCallerHeaders(newReq()), 0},
		{"trusted service claim", withTrustedServiceCallerHeaders(newReq(), "sa-2"), 0},
		{"plain user", withNonOperatorCallerHeaders(newReq()), connect.CodePermissionDenied},
		{"tenant service account", withServiceAccountCallerHeaders(newReq(), "tenant-sa"), connect.CodePermissionDenied},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			trusted := &fakePlatformTrustedSystemServices{getByServiceNameResult: registered}
			s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

			// Act
			_, err := s.GetTrustedSystemServiceByName(connecttest.WithRequest(t, context.Background(), tc.req))

			// Assert
			if tc.want == 0 {
				if err != nil {
					t.Fatalf("GetTrustedSystemServiceByName: %v, want allowed", err)
				}
				return
			}
			requireConnectCode(t, err, tc.want)
		})
	}
}
