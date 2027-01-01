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

func newServiceGroupMemberServer(groups *fakePlatformServiceGroups, trusted *fakePlatformTrustedSystemServices) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil,
		platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, trusted,
		&fakePlatformRoleBindingCreator{}, groups)
}

func TestPlatformServer_JoinServiceGroup_AddsTheAccountWithoutTrustingIt(t *testing.T) {
	// Arrange
	groups, trusted := &fakePlatformServiceGroups{}, &fakePlatformTrustedSystemServices{}
	s := newServiceGroupMemberServer(groups, trusted)

	// Act
	_, err := s.JoinServiceGroup(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.JoinServiceGroupRequest{ServiceAccountId: "sa-cache", Service: "registry"})))

	// Assert
	if err != nil {
		t.Fatalf("JoinServiceGroup: %v", err)
	}
	if len(groups.joined) != 1 || groups.joined[0] != "registry/sa-cache" {
		t.Fatalf("joined = %v, want [registry/sa-cache]", groups.joined)
	}
	if trusted.gotRegisterSA != "" {
		t.Fatalf("the account was registered as trusted: %q", trusted.gotRegisterSA)
	}
}

func TestPlatformServer_LeaveServiceGroup_RemovesTheAccount(t *testing.T) {
	groups := &fakePlatformServiceGroups{}
	s := newServiceGroupMemberServer(groups, &fakePlatformTrustedSystemServices{})

	_, err := s.LeaveServiceGroup(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.LeaveServiceGroupRequest{ServiceAccountId: "sa-cache", Service: "registry"})))

	if err != nil {
		t.Fatalf("LeaveServiceGroup: %v", err)
	}
	if len(groups.left) != 1 || groups.left[0] != "registry/sa-cache" {
		t.Fatalf("left = %v, want [registry/sa-cache]", groups.left)
	}
}

func TestPlatformServer_ServiceGroupMembership_RefusesWhoIsNotAnOperator(t *testing.T) {
	for name, caller := range map[string]func(*iamv1.JoinServiceGroupRequest) *iamv1.JoinServiceGroupRequest{
		"non-operator user": withNonOperatorCallerHeaders[iamv1.JoinServiceGroupRequest],
		"trusted system service": func(r *iamv1.JoinServiceGroupRequest) *iamv1.JoinServiceGroupRequest {
			return withTrustedServiceCallerHeaders(r, "sa-x")
		},
	} {
		t.Run(name, func(t *testing.T) {
			groups := &fakePlatformServiceGroups{}
			s := newServiceGroupMemberServer(groups, &fakePlatformTrustedSystemServices{})

			_, err := s.JoinServiceGroup(connecttest.WithRequest(t, context.Background(), caller(&iamv1.JoinServiceGroupRequest{ServiceAccountId: "sa-cache", Service: "registry"})))

			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
			}
			if len(groups.joined) != 0 {
				t.Fatalf("joined despite the refusal: %v", groups.joined)
			}
		})
	}
}

func TestPlatformServer_JoinServiceGroup_RejectsAnEmptyField(t *testing.T) {
	for name, req := range map[string]*iamv1.JoinServiceGroupRequest{
		"no account": {Service: "registry"},
		"no service": {ServiceAccountId: "sa-cache"},
	} {
		t.Run(name, func(t *testing.T) {
			groups := &fakePlatformServiceGroups{}
			s := newServiceGroupMemberServer(groups, &fakePlatformTrustedSystemServices{})

			_, err := s.JoinServiceGroup(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(req)))

			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("code = %v (%v), want InvalidArgument", connect.CodeOf(err), err)
			}
			if len(groups.joined) != 0 {
				t.Fatalf("joined: %v", groups.joined)
			}
		})
	}
}

func TestPlatformServer_JoinServiceGroup_FailsWhenTheGroupCannotBeChanged(t *testing.T) {
	groups := &fakePlatformServiceGroups{memberErr: errors.New("db down")}
	s := newServiceGroupMemberServer(groups, &fakePlatformTrustedSystemServices{})

	_, err := s.JoinServiceGroup(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.JoinServiceGroupRequest{ServiceAccountId: "sa-cache", Service: "registry"})))

	if err == nil {
		t.Fatal("JoinServiceGroup succeeded, want a failure")
	}
}
