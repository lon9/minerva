package repo_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

const testProjectID = "00000000-0000-0000-0000-000000000020"

func TestGroupRepository_CreateAndGet(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	id, err := groups.Create(ctx, testProjectID, "engineering")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := groups.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ProjectID != testProjectID || got.Name != "engineering" {
		t.Fatalf("unexpected group: %+v", got)
	}
}

func TestGroupRepository_AddAndListMembers(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	groupID, err := groups.Create(ctx, testProjectID, "engineering")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	user := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000b1"}
	if err := groups.AddMember(ctx, groupID, user); err != nil {
		t.Fatalf("add member: %v", err)
	}

	members, err := groups.ListMembers(ctx, groupID)
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if len(members) != 1 || members[0] != user {
		t.Fatalf("unexpected members: %+v", members)
	}

	if err := groups.RemoveMember(ctx, groupID, user); err != nil {
		t.Fatalf("remove member: %v", err)
	}
	members, err = groups.ListMembers(ctx, groupID)
	if err != nil {
		t.Fatalf("list members after remove: %v", err)
	}
	if len(members) != 0 {
		t.Fatalf("expected no members after remove, got %+v", members)
	}
}

func TestGroupRepository_AddMemberRejectsCycle(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	groupA, err := groups.Create(ctx, testProjectID, "group-a")
	if err != nil {
		t.Fatalf("create group-a: %v", err)
	}
	groupB, err := groups.Create(ctx, testProjectID, "group-b")
	if err != nil {
		t.Fatalf("create group-b: %v", err)
	}

	// group-a contains group-b.
	if err := groups.AddMember(ctx, groupA, rbac.Principal{Type: rbac.PrincipalGroup, ID: groupB}); err != nil {
		t.Fatalf("add group-b to group-a: %v", err)
	}

	// group-b containing group-a would create a cycle; must be rejected.
	err = groups.AddMember(ctx, groupB, rbac.Principal{Type: rbac.PrincipalGroup, ID: groupA})
	if err == nil {
		t.Fatal("expected cycle to be rejected")
	}
}

func TestGroupRepository_ResolveAncestorGroupIDs(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	// g1 contains g2 contains g3; user is a direct member of g3.
	g1, err := groups.Create(ctx, testProjectID, "g1")
	if err != nil {
		t.Fatalf("create g1: %v", err)
	}
	g2, err := groups.Create(ctx, testProjectID, "g2")
	if err != nil {
		t.Fatalf("create g2: %v", err)
	}
	g3, err := groups.Create(ctx, testProjectID, "g3")
	if err != nil {
		t.Fatalf("create g3: %v", err)
	}
	if err := groups.AddMember(ctx, g1, rbac.Principal{Type: rbac.PrincipalGroup, ID: g2}); err != nil {
		t.Fatalf("g1 contains g2: %v", err)
	}
	if err := groups.AddMember(ctx, g2, rbac.Principal{Type: rbac.PrincipalGroup, ID: g3}); err != nil {
		t.Fatalf("g2 contains g3: %v", err)
	}

	user := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000c1"}
	if err := groups.AddMember(ctx, g3, user); err != nil {
		t.Fatalf("add user to g3: %v", err)
	}

	got, err := groups.ResolveAncestorGroupIDs(ctx, user)
	if err != nil {
		t.Fatalf("resolve ancestors: %v", err)
	}
	sort.Strings(got)
	want := []string{g1, g2, g3}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestGroupRepository_AffectedProjectIDs_IncludesOwnProjectWhenNoAncestors(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	groupID, err := groups.Create(ctx, testProjectID, "standalone")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	got, err := groups.AffectedProjectIDs(ctx, groupID)
	if err != nil {
		t.Fatalf("affected project ids: %v", err)
	}
	if len(got) != 1 || got[0] != testProjectID {
		t.Fatalf("got %v, want [%s]", got, testProjectID)
	}
}

func TestGroupRepository_AffectedProjectIDs_IncludesAncestorGroupsProjectsAcrossProjects(t *testing.T) {
	// A group's membership can affect a different project's cache too: if
	// child (project A) is nested inside parent (project B), a
	// role_binding on parent within project B also grants permissions to
	// child's members, so changing child's membership must invalidate both
	// project A and project B (design doc 6.5's project-scoped bulk
	// invalidation, applied across the whole ancestor chain rather than
	// just the modified group's own project_id).
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	const otherProjectID = "00000000-0000-0000-0000-000000000030"
	child, err := groups.Create(ctx, testProjectID, "child")
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	parent, err := groups.Create(ctx, otherProjectID, "parent")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := groups.AddMember(ctx, parent, rbac.Principal{Type: rbac.PrincipalGroup, ID: child}); err != nil {
		t.Fatalf("parent contains child: %v", err)
	}

	got, err := groups.AffectedProjectIDs(ctx, child)
	if err != nil {
		t.Fatalf("affected project ids: %v", err)
	}
	sort.Strings(got)
	want := []string{testProjectID, otherProjectID}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestGroupRepository_AffectedProjectIDs_IncludesProjectsBindingTheGroupOrAnAncestor(t *testing.T) {
	// A group owned by one project (e.g. the internal project, ADR-0098)
	// can be the principal of a role_binding in a different project. A
	// membership change on that group - or on a group nested inside it -
	// changes the effective permissions in the binding's project, so that
	// project's cache must be invalidated too.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	const (
		ancestorBindingProjectID = "00000000-0000-0000-0000-000000000031"
		ownBindingProjectID      = "00000000-0000-0000-0000-000000000032"
	)
	child, err := groups.Create(ctx, testProjectID, "child")
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	parent, err := groups.Create(ctx, testProjectID, "parent")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := groups.AddMember(ctx, parent, rbac.Principal{Type: rbac.PrincipalGroup, ID: child}); err != nil {
		t.Fatalf("parent contains child: %v", err)
	}
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	for projectID, groupID := range map[string]string{ancestorBindingProjectID: parent, ownBindingProjectID: child} {
		if _, err := bindings.Create(ctx, rbac.RoleBinding{
			ProjectID: projectID,
			Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: groupID},
			RoleID:    roleID,
		}); err != nil {
			t.Fatalf("bind group %s in %s: %v", groupID, projectID, err)
		}
	}

	got, err := groups.AffectedProjectIDs(ctx, child)
	if err != nil {
		t.Fatalf("affected project ids: %v", err)
	}
	sort.Strings(got)
	want := []string{testProjectID, ancestorBindingProjectID, ownBindingProjectID}
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGroupRepository_DeleteReturnsNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	err := groups.Delete(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestGroupRepository_DeleteRemovesTheRow(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	id, err := groups.Create(ctx, testProjectID, "to-delete")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := groups.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}

	_, err = groups.GetByID(ctx, id)
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v after delete, want repo.ErrNotFound", err)
	}
}

// TestGroupRepository_DeleteWithMembersAndAsMemberSucceeds covers the two
// FK/reference shapes a Group can be involved in (design doc 5): its own
// group_members rows (group_id has a real FK, so a naive DELETE FROM groups
// would violate it) and rows where this group is itself a member of another
// group (member_id is polymorphic with no FK, but a dangling reference
// after delete would leave AffectedProjectIDs/ListMembers resolving into a
// group that no longer exists). Delete must clean up both directions.
func TestGroupRepository_DeleteWithMembersAndAsMemberSucceeds(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	parent, err := groups.Create(ctx, testProjectID, "parent")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child, err := groups.Create(ctx, testProjectID, "child")
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000d1"}

	if err := groups.AddMember(ctx, parent, rbac.Principal{Type: rbac.PrincipalGroup, ID: child}); err != nil {
		t.Fatalf("parent contains child: %v", err)
	}
	if err := groups.AddMember(ctx, child, user); err != nil {
		t.Fatalf("add user to child: %v", err)
	}

	if err := groups.Delete(ctx, child); err != nil {
		t.Fatalf("delete child: %v", err)
	}

	members, err := groups.ListMembers(ctx, parent)
	if err != nil {
		t.Fatalf("list parent members: %v", err)
	}
	if len(members) != 0 {
		t.Fatalf("expected parent to have no members after its only child was deleted, got %+v", members)
	}
}

func TestGroupRepository_ListOnlyReturnsGroupsInTheGivenProject(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	const otherProjectID = "00000000-0000-0000-0000-000000000031"

	wantID, err := groups.Create(ctx, testProjectID, "in-project")
	if err != nil {
		t.Fatalf("create in-project group: %v", err)
	}
	if _, err := groups.Create(ctx, otherProjectID, "other-project"); err != nil {
		t.Fatalf("create other-project group: %v", err)
	}

	page, nextPageToken, err := groups.List(ctx, testProjectID, 10, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page) != 1 || page[0].ID != wantID {
		t.Fatalf("expected exactly the in-project group, got %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}

func TestGroupRepository_ListReturnsAllGroupsAcrossPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	const total = 5
	want := map[string]bool{}
	for i := range total {
		id, err := groups.Create(ctx, testProjectID, fmt.Sprintf("group-%d", i))
		if err != nil {
			t.Fatalf("create fixture group %d: %v", i, err)
		}
		want[id] = true
	}

	got := map[string]bool{}
	pageToken := ""
	pages := 0
	for {
		page, nextPageToken, err := groups.List(ctx, testProjectID, 2, pageToken)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		pages++
		if pages > total+1 {
			t.Fatalf("list did not terminate: pageToken loop exceeded expected page count")
		}
		for _, g := range page {
			if got[g.ID] {
				t.Fatalf("group %s returned twice across pages", g.ID)
			}
			got[g.ID] = true
		}
		if nextPageToken == "" {
			break
		}
		pageToken = nextPageToken
	}

	if len(got) != len(want) {
		t.Fatalf("got %d groups, want %d", len(got), len(want))
	}
}

// role_bindings.principal_id is polymorphic with no FK, so deleting a Group
// must remove the bindings that granted a role to it; otherwise they linger in
// ListByProject for a principal that no longer exists.
func TestGroupRepository_DeleteRemovesRoleBindingsGrantedToTheGroup(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	doomed, err := groups.Create(ctx, testProjectID, "doomed")
	if err != nil {
		t.Fatalf("create doomed group: %v", err)
	}
	survivor, err := groups.Create(ctx, testProjectID, "survivor")
	if err != nil {
		t.Fatalf("create surviving group: %v", err)
	}
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "viewer", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	for _, id := range []string{doomed, survivor} {
		if _, err := bindings.Create(ctx, rbac.RoleBinding{
			ProjectID: testProjectID,
			Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: id},
			RoleID:    roleID,
		}); err != nil {
			t.Fatalf("bind %s: %v", id, err)
		}
	}

	// Act
	if err := groups.Delete(ctx, doomed); err != nil {
		t.Fatalf("delete group: %v", err)
	}

	// Assert
	got, err := bindings.ListByProject(ctx, testProjectID)
	if err != nil {
		t.Fatalf("list bindings: %v", err)
	}
	if len(got) != 1 || got[0].Principal.ID != survivor {
		t.Fatalf("want only the surviving group's binding, got %+v", got)
	}
}

func TestGroupRepository_EnsureByNameCreatesOnceAndReturnsTheSameIDOnRepeat(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)

	// Act
	first, err := groups.EnsureByName(ctx, testProjectID, "build-controllers")
	if err != nil {
		t.Fatalf("EnsureByName first: %v", err)
	}
	second, err := groups.EnsureByName(ctx, testProjectID, "build-controllers")
	if err != nil {
		t.Fatalf("EnsureByName second: %v", err)
	}
	other, err := groups.EnsureByName(ctx, testProjectID, "orchestrator-controllers")
	if err != nil {
		t.Fatalf("EnsureByName other: %v", err)
	}

	// Assert
	if first == "" || first != second {
		t.Fatalf("ids = %q, %q, want the same non-empty id", first, second)
	}
	if other == first {
		t.Fatalf("a different name must map to a different group, got %q twice", other)
	}
}

func TestGroupRepository_AddMemberIsIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)
	groupID, err := groups.Create(ctx, testProjectID, "build-controllers")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	member := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "00000000-0000-0000-0000-0000000000aa"}

	// Act
	if err := groups.AddMember(ctx, groupID, member); err != nil {
		t.Fatalf("AddMember first: %v", err)
	}
	err = groups.AddMember(ctx, groupID, member)
	members, listErr := groups.ListMembers(ctx, groupID)

	// Assert
	if err != nil {
		t.Fatalf("AddMember repeat: %v, want nil", err)
	}
	if listErr != nil || len(members) != 1 {
		t.Fatalf("members = %v, %v, want exactly one", members, listErr)
	}
}

func TestGroupRepository_FilterInProjectReturnsOnlyGroupsOfThatProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	groups := repo.NewGroupRepository(dbtest.NewPostgres(t))
	const internalProject = "00000000-0000-0000-0000-000000000001"
	const tenantProject = "00000000-0000-0000-0000-0000000000aa"
	serviceGroup, err := groups.Create(ctx, internalProject, "build-controllers")
	if err != nil {
		t.Fatalf("Create internal group: %v", err)
	}
	tenantGroup, err := groups.Create(ctx, tenantProject, "devs")
	if err != nil {
		t.Fatalf("Create tenant group: %v", err)
	}

	// Act
	got, err := groups.FilterInProject(ctx, internalProject, []string{serviceGroup, tenantGroup})

	// Assert
	if err != nil {
		t.Fatalf("FilterInProject: %v", err)
	}
	if len(got) != 1 || got[0] != serviceGroup {
		t.Fatalf("FilterInProject = %v, want [%s]", got, serviceGroup)
	}
}

func TestGroupRepository_AddMemberRejectsAProjectAgent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)
	groupID, err := groups.Create(ctx, testProjectID, "engineering")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Act
	err = groups.AddMember(ctx, groupID, rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "00000000-0000-0000-0000-0000000000b1"})

	// Assert
	if err == nil {
		t.Fatalf("a project agent must not be accepted as a group member")
	}
}

// A failure part-way through Delete must leave the group intact: the member
// rows are not removed while the groups row (and its role bindings) remain.
func TestGroupRepository_DeleteFailingMidwayRemovesNothing(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	groups := repo.NewGroupRepository(pool)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	id, err := groups.Create(ctx, testProjectID, "doomed")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000e1"}
	if err := groups.AddMember(ctx, id, user); err != nil {
		t.Fatalf("add member: %v", err)
	}
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "viewer", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if _, err := bindings.Create(ctx, rbac.RoleBinding{
		ProjectID: testProjectID, Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: id}, RoleID: roleID,
	}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	// Inject a failure at the role_bindings step of the delete.
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION fail_binding_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$;
		CREATE TRIGGER fail_binding_delete BEFORE DELETE ON role_bindings FOR EACH ROW EXECUTE FUNCTION fail_binding_delete();`); err != nil {
		t.Fatalf("inject failure: %v", err)
	}

	// Act
	err = groups.Delete(ctx, id)

	// Assert
	if err == nil {
		t.Fatal("Delete succeeded, want the injected failure")
	}
	if _, err := groups.GetByID(ctx, id); err != nil {
		t.Fatalf("the group must still exist: %v", err)
	}
	members, err := groups.ListMembers(ctx, id)
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if len(members) != 1 {
		t.Fatalf("members = %+v, want the 1 member kept because the delete rolled back", members)
	}
}
