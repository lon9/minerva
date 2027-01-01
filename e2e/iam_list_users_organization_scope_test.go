package e2e

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/dbtest"
	organizationdbtest "github.com/lon9/minerva/db/organization/dbtest"
	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// TestIAMListUsers_ReturnsOnlyTheRequestedOrganizationsMembers covers the
// Organization scoping of IamAdminService.ListUsers on real Postgres (IAM's
// users, Organization Service's members): a member sees their own
// Organization's members and nobody else - not the members of another
// Organization, and not users who belong to none - and a user outside the
// Organization cannot list it at all.
func TestIAMListUsers_ReturnsOnlyTheRequestedOrganizationsMembers(t *testing.T) {
	ctx := context.Background()

	// Arrange: five IAM users; org-a = {alice, bob}, org-b = {carol}, dave and
	// erin belong to no Organization.
	iamPool := dbtest.NewPostgres(t)
	userRepo := repo.NewUserRepository(iamPool)
	userIDs := map[string]string{}
	for _, name := range []string{"alice", "bob", "carol", "dave", "erin"} {
		var id string
		if err := iamPool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, name+"@example.com").Scan(&id); err != nil {
			t.Fatalf("insert user %s: %v", name, err)
		}
		userIDs[name] = id
	}

	orgPool := organizationdbtest.NewPostgres(t)
	orgRepo := organizationrepo.NewOrganizationRepository(orgPool)
	memberRepo := organizationrepo.NewMemberRepository(orgPool)
	orgA, err := orgRepo.Create(ctx, "org-a", userIDs["alice"])
	if err != nil {
		t.Fatalf("create org-a: %v", err)
	}
	orgB, err := orgRepo.Create(ctx, "org-b", userIDs["carol"])
	if err != nil {
		t.Fatalf("create org-b: %v", err)
	}
	for _, m := range []struct{ org, user, role string }{
		{orgA.ID, "alice", "owner"}, {orgA.ID, "bob", "member"}, {orgB.ID, "carol", "owner"},
	} {
		if _, err := memberRepo.AddMember(ctx, m.org, userIDs[m.user], m.role); err != nil {
			t.Fatalf("add %s to %s: %v", m.user, m.org, err)
		}
	}

	server := admin.NewServer(admin.NewUserService(userRepo), nil, nil, nil, nil, nil, nil, nil, nil,
		admin.WithOrganizationMembers(organizationMemberDirectory{members: memberRepo}))
	list := func(callerName, organizationID string) (*iamv1.ListUsersResponse, error) {
		req := &iamv1.ListUsersRequest{OrganizationId: organizationID}
		ctx, info := connect.NewClientContext(ctx)
		info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
		info.RequestHeader().Set(forwardauth.HeaderPrincipalID, userIDs[callerName])
		resp, err := server.ListUsers(connecttest.WithRequest(t, ctx, req))
		if err != nil {
			return nil, err
		}
		return resp, nil
	}

	// Act + Assert: a member lists exactly their own Organization's members.
	got, err := list("bob", orgA.ID)
	if err != nil {
		t.Fatalf("bob ListUsers(org-a): %v", err)
	}
	emails := map[string]bool{}
	for _, u := range got.GetUsers() {
		emails[u.GetEmail()] = true
	}
	if len(emails) != 2 || !emails["alice@example.com"] || !emails["bob@example.com"] {
		t.Fatalf("org-a listing = %v, want exactly alice and bob", emails)
	}

	// Act + Assert: a member of another Organization is refused.
	if _, err := list("carol", orgA.ID); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("carol ListUsers(org-a) code = %v, want PermissionDenied", connect.CodeOf(err))
	}
	// Act + Assert: so is a user who belongs to no Organization.
	if _, err := list("dave", orgA.ID); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("dave ListUsers(org-a) code = %v, want PermissionDenied", connect.CodeOf(err))
	}
}

// TestIAMListUsers_SkipsAMemberWhoseIdIsNotAUser covers Organization Service
// holding free-form principal ids: a member id that is not a UUID must be skipped,
// not fail the listing for everyone else in the Organization.
func TestIAMListUsers_SkipsAMemberWhoseIdIsNotAUser(t *testing.T) {
	ctx := context.Background()

	// Arrange
	iamPool := dbtest.NewPostgres(t)
	userRepo := repo.NewUserRepository(iamPool)
	var aliceID string
	if err := iamPool.QueryRow(ctx, `INSERT INTO users (email) VALUES ('alice@example.com') RETURNING id`).Scan(&aliceID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	orgPool := organizationdbtest.NewPostgres(t)
	org, err := organizationrepo.NewOrganizationRepository(orgPool).Create(ctx, "org", aliceID)
	if err != nil {
		t.Fatalf("create org: %v", err)
	}
	memberRepo := organizationrepo.NewMemberRepository(orgPool)
	for _, principalID := range []string{aliceID, "not-a-uuid"} {
		if _, err := memberRepo.AddMember(ctx, org.ID, principalID, "member"); err != nil {
			t.Fatalf("add member %q: %v", principalID, err)
		}
	}
	server := admin.NewServer(admin.NewUserService(userRepo), nil, nil, nil, nil, nil, nil, nil, nil,
		admin.WithOrganizationMembers(organizationMemberDirectory{members: memberRepo}))
	req := &iamv1.ListUsersRequest{OrganizationId: org.ID}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, aliceID)

	// Act
	resp, err := server.ListUsers(connecttest.WithRequest(t, ctx, req))

	// Assert
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(resp.GetUsers()) != 1 || resp.GetUsers()[0].GetEmail() != "alice@example.com" {
		t.Fatalf("users = %v, want only alice", resp.GetUsers())
	}
}
