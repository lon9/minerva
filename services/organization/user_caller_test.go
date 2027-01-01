package organization_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/connecttest"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func asServiceAccount[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")
	return req
}

// A membership names only a principal ID, so a ServiceAccount can be stored as an owner. Whoever
// manages that account could then run the Organization, so only Users may change one (F2).
func TestServer_OnlyUsersChangeAnOrganization(t *testing.T) {
	notReached := errors.New("the service was called")
	s := newOrgTestServer(&fakeOrgService{err: notReached}, &fakeMemberService{err: notReached})
	for name, call := range map[string]func() error{
		"create": func() error {
			_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), asServiceAccount(&organizationv1.CreateOrganizationRequest{Name: "acme"})))
			return err
		},
		"add a member": func() error {
			_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), asServiceAccount(&organizationv1.AddMemberRequest{OrganizationId: "org-1", PrincipalId: "u", Role: "owner"})))
			return err
		},
		"remove a member": func() error {
			_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), asServiceAccount(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "u"})))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := call(); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("err = %v, want PermissionDenied before the service is called", err)
			}
		})
	}
}
