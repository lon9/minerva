package organizationrepo_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/db/organization/dbtest"
	"github.com/lon9/minerva/db/organizationrepo"
)

func TestMemberRepository_AddIsListMembers(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}

	if _, err := members.AddMember(ctx, org.ID, "owner-1", "owner"); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	added, err := members.AddMember(ctx, org.ID, "member-1", "member")
	if err != nil {
		t.Fatalf("add member: %v", err)
	}
	if added.OrganizationID != org.ID || added.PrincipalID != "member-1" || added.Role != "member" {
		t.Fatalf("added = %+v, want organization_id=%s principal_id=member-1 role=member", added, org.ID)
	}

	isMember, err := members.IsMember(ctx, org.ID, "member-1")
	if err != nil {
		t.Fatalf("is member: %v", err)
	}
	if !isMember {
		t.Fatalf("IsMember(member-1) = false, want true")
	}

	isMember, err = members.IsMember(ctx, org.ID, "stranger")
	if err != nil {
		t.Fatalf("is member: %v", err)
	}
	if isMember {
		t.Fatalf("IsMember(stranger) = true, want false")
	}

	page, _, err := members.ListMembers(ctx, org.ID, 50, "")
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("len(page) = %d, want 2", len(page))
	}
}

// TestMemberRepository_EnsureMember covers EnsureMember (ADR-0058's
// 2026-09-25 追記 2件目, the bootstrap Operator's platform Organization
// membership): unlike AddMember, it must succeed even before the
// Organization has any owner (there is nobody yet to authorize the first
// add), and calling it twice for the same principal must not error.
func TestMemberRepository_EnsureMember(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "platform", "system")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}

	if err := members.EnsureMember(ctx, org.ID, "operator-1", "owner"); err != nil {
		t.Fatalf("ensure member (first call, no existing owner): %v", err)
	}
	// Calling it again for the same principal (e.g. a second login) must be
	// a no-op, not a unique-violation error.
	if err := members.EnsureMember(ctx, org.ID, "operator-1", "owner"); err != nil {
		t.Fatalf("ensure member (second call, idempotent): %v", err)
	}

	m, err := members.GetMember(ctx, org.ID, "operator-1")
	if err != nil {
		t.Fatalf("get member: %v", err)
	}
	if m.Role != "owner" {
		t.Fatalf("role = %q, want owner", m.Role)
	}
}

func TestMemberRepository_RemoveMember(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	if _, err := members.AddMember(ctx, org.ID, "owner-1", "owner"); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if _, err := members.AddMember(ctx, org.ID, "member-1", "member"); err != nil {
		t.Fatalf("add member: %v", err)
	}

	if err := members.RemoveMember(ctx, org.ID, "member-1"); err != nil {
		t.Fatalf("remove member: %v", err)
	}

	isMember, err := members.IsMember(ctx, org.ID, "member-1")
	if err != nil {
		t.Fatalf("is member: %v", err)
	}
	if isMember {
		t.Fatalf("IsMember(member-1) after remove = true, want false")
	}
}

func TestMemberRepository_RemoveMemberReturnsErrNotFoundForMissingMember(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}

	err = members.RemoveMember(ctx, org.ID, "nobody")
	if !errors.Is(err, organizationrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestMemberRepository_RemoveMemberRejectsLastOwner: design doc 3.1節/
// docs/todo/organization-service-implementation-todo.md Phase 2 -
// RemoveMember must refuse to remove an Organization's last owner, so an
// Organization can never end up without one.
func TestMemberRepository_RemoveMemberRejectsLastOwner(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	if _, err := members.AddMember(ctx, org.ID, "owner-1", "owner"); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	err = members.RemoveMember(ctx, org.ID, "owner-1")
	if !errors.Is(err, organizationrepo.ErrLastOwner) {
		t.Fatalf("err = %v, want ErrLastOwner", err)
	}

	isMember, isMemberErr := members.IsMember(ctx, org.ID, "owner-1")
	if isMemberErr != nil {
		t.Fatalf("is member: %v", isMemberErr)
	}
	if !isMember {
		t.Fatalf("owner-1 was removed despite ErrLastOwner")
	}
}

// TestMemberRepository_RemoveMemberAllowsRemovingOwnerWhenAnotherOwnerRemains
// covers the non-last-owner case: RemoveMember must still succeed for an
// owner as long as at least one other owner remains afterward.
func TestMemberRepository_RemoveMemberAllowsRemovingOwnerWhenAnotherOwnerRemains(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	if _, err := members.AddMember(ctx, org.ID, "owner-1", "owner"); err != nil {
		t.Fatalf("add owner-1: %v", err)
	}
	if _, err := members.AddMember(ctx, org.ID, "owner-2", "owner"); err != nil {
		t.Fatalf("add owner-2: %v", err)
	}

	if err := members.RemoveMember(ctx, org.ID, "owner-1"); err != nil {
		t.Fatalf("remove owner-1: %v", err)
	}

	isMember, err := members.IsMember(ctx, org.ID, "owner-1")
	if err != nil {
		t.Fatalf("is member: %v", err)
	}
	if isMember {
		t.Fatalf("owner-1 still a member after remove")
	}
}

func TestMemberRepository_ListMembersReturnsAllPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}

	const total = 5
	want := make(map[string]bool, total)
	for i := range total {
		principalID := fmt.Sprintf("member-%d", i)
		if _, err := members.AddMember(ctx, org.ID, principalID, "member"); err != nil {
			t.Fatalf("add member %s: %v", principalID, err)
		}
		want[principalID] = true
	}

	seen := map[string]int{}
	pageToken := ""
	for {
		page, next, err := members.ListMembers(ctx, org.ID, 2, pageToken)
		if err != nil {
			t.Fatalf("list members: %v", err)
		}
		for _, m := range page {
			seen[m.PrincipalID]++
		}
		if next == "" {
			break
		}
		pageToken = next
	}

	for id, count := range seen {
		if count > 1 {
			t.Fatalf("member %s appeared %d times across pages, want at most once (duplicate)", id, count)
		}
	}
	for id := range want {
		if seen[id] != 1 {
			t.Fatalf("missing member %s across pages", id)
		}
	}
}

// TestMemberRepository_GetMember: services/organization's member_service.go
// (Phase 2) uses this to decide whether a caller is an owner of an
// Organization (design doc 3.1節: AddMember/RemoveMember require the caller
// to be an owner).
func TestMemberRepository_GetMember(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	if _, err := members.AddMember(ctx, org.ID, "owner-1", "owner"); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	got, err := members.GetMember(ctx, org.ID, "owner-1")
	if err != nil {
		t.Fatalf("get member: %v", err)
	}
	if got.OrganizationID != org.ID || got.PrincipalID != "owner-1" || got.Role != "owner" {
		t.Fatalf("got = %+v, want organization_id=%s principal_id=owner-1 role=owner", got, org.ID)
	}
}

func TestMemberRepository_GetMemberReturnsErrNotFoundForNonMember(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	org, err := organizations.Create(ctx, "acme", "owner-1")
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}

	_, err = members.GetMember(ctx, org.ID, "stranger")
	if !errors.Is(err, organizationrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMemberRepository_ListOrganizationIDsForPrincipal(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)

	orgA, err := organizations.Create(ctx, "a", "user-1")
	if err != nil {
		t.Fatalf("create org a: %v", err)
	}
	orgB, err := organizations.Create(ctx, "b", "user-1")
	if err != nil {
		t.Fatalf("create org b: %v", err)
	}
	orgC, err := organizations.Create(ctx, "c", "user-1")
	if err != nil {
		t.Fatalf("create org c: %v", err)
	}
	if _, err := members.AddMember(ctx, orgA.ID, "user-1", "owner"); err != nil {
		t.Fatalf("add to a: %v", err)
	}
	if _, err := members.AddMember(ctx, orgB.ID, "user-1", "member"); err != nil {
		t.Fatalf("add to b: %v", err)
	}
	if _, err := members.AddMember(ctx, orgC.ID, "someone-else", "owner"); err != nil {
		t.Fatalf("add to c: %v", err)
	}

	ids, err := members.ListOrganizationIDsForPrincipal(ctx, "user-1")
	if err != nil {
		t.Fatalf("list organization ids: %v", err)
	}
	got := map[string]bool{}
	for _, id := range ids {
		got[id] = true
	}
	if !got[orgA.ID] || !got[orgB.ID] {
		t.Fatalf("ids = %v, want to include %s and %s", ids, orgA.ID, orgB.ID)
	}
	if got[orgC.ID] {
		t.Fatalf("ids = %v, want to exclude %s", ids, orgC.ID)
	}
}
