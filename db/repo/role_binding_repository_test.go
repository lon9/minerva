package repo_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

func TestRoleBindingRepository_CreateListDelete(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000010"
	binding := rbac.RoleBinding{
		ProjectID: projectID,
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000a1"},
		RoleID:    roleID,
	}

	id, err := bindings.Create(ctx, binding)
	if err != nil {
		t.Fatalf("create binding: %v", err)
	}

	got, err := bindings.ListByProject(ctx, projectID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || got[0].RoleID != roleID || got[0].ProjectID != projectID {
		t.Fatalf("unexpected bindings: %+v", got)
	}
	if got[0].Principal != binding.Principal {
		t.Fatalf("unexpected principal: %+v", got[0].Principal)
	}

	deletedProjectID, err := bindings.Delete(ctx, id)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deletedProjectID != projectID {
		t.Fatalf("delete returned project_id %q, want %q", deletedProjectID, projectID)
	}

	got, err = bindings.ListByProject(ctx, projectID)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no bindings after delete, got %+v", got)
	}
}

func TestRoleBindingRepository_GetByID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000014"
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000a3"}
	id, err := bindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: principal, RoleID: roleID})
	if err != nil {
		t.Fatalf("create binding: %v", err)
	}

	got, err := bindings.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.ID != id || got.ProjectID != projectID || got.RoleID != roleID || got.Principal != principal {
		t.Fatalf("GetByID = %+v, want id=%s project=%s role=%s principal=%+v", got, id, projectID, roleID, principal)
	}
}

func TestRoleBindingRepository_GetByIDReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	bindings := repo.NewRoleBindingRepository(pool)

	_, err := bindings.GetByID(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("GetByID err = %v, want repo.ErrNotFound", err)
	}
}

func TestRoleBindingRepository_CreateReturnsErrRoleBindingAlreadyExistsForADuplicate(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000015"
	binding := rbac.RoleBinding{
		ProjectID: projectID,
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000a4"},
		RoleID:    roleID,
	}
	if _, err := bindings.Create(ctx, binding); err != nil {
		t.Fatalf("create first binding: %v", err)
	}

	_, err = bindings.Create(ctx, binding)

	if !errors.Is(err, repo.ErrRoleBindingAlreadyExists) {
		t.Fatalf("got err %v, want repo.ErrRoleBindingAlreadyExists", err)
	}
}

func TestRoleBindingRepository_ListOnlyReturnsBindingsInTheGivenProject(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000011"
	const otherProjectID = "00000000-0000-0000-0000-000000000012"
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000a2"}

	wantID, err := bindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: principal, RoleID: roleID})
	if err != nil {
		t.Fatalf("create in-project binding: %v", err)
	}
	if _, err := bindings.Create(ctx, rbac.RoleBinding{ProjectID: otherProjectID, Principal: principal, RoleID: roleID}); err != nil {
		t.Fatalf("create other-project binding: %v", err)
	}

	page, nextPageToken, err := bindings.List(ctx, projectID, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page) != 1 || page[0].ID != wantID || page[0].RoleID != roleID || page[0].Principal != principal {
		t.Fatalf("expected exactly the in-project binding, got %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}

func TestRoleBindingRepository_ListByPrincipalReturnsOnlyThatPrincipalsBindingsInTheProject(t *testing.T) {
	// Arrange: a group bound in two Projects, and another principal in the first
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	const projectID = "00000000-0000-0000-0000-000000000021"
	const otherProjectID = "00000000-0000-0000-0000-000000000022"
	group := rbac.Principal{Type: rbac.PrincipalGroup, ID: "00000000-0000-0000-0000-0000000000b1"}
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: group.ID} // same id, other type
	for _, b := range []rbac.RoleBinding{
		{ProjectID: projectID, Principal: group, RoleID: roleID},
		{ProjectID: otherProjectID, Principal: group, RoleID: roleID},
		{ProjectID: projectID, Principal: user, RoleID: roleID},
	} {
		if _, err := bindings.Create(ctx, b); err != nil {
			t.Fatalf("create binding: %v", err)
		}
	}

	// Act
	got, err := bindings.ListByPrincipal(ctx, projectID, group)

	// Assert
	if err != nil {
		t.Fatalf("ListByPrincipal: %v", err)
	}
	if len(got) != 1 || got[0].Principal != group || got[0].ProjectID != projectID || got[0].RoleID != roleID {
		t.Fatalf("want only the group's binding in the Project, got %+v", got)
	}
}

func TestRoleBindingRepository_ListReturnsAllBindingsAcrossPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}

	const projectID = "00000000-0000-0000-0000-000000000013"
	const total = 5
	want := map[string]bool{}
	for i := range total {
		principal := rbac.Principal{Type: rbac.PrincipalUser, ID: fmt.Sprintf("00000000-0000-0000-0000-0000000001%02d", i)}
		id, err := bindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: principal, RoleID: roleID})
		if err != nil {
			t.Fatalf("create fixture binding %d: %v", i, err)
		}
		want[id] = true
	}

	got := map[string]bool{}
	pageToken := ""
	pages := 0
	for {
		page, nextPageToken, err := bindings.List(ctx, projectID, 2, pageToken)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		pages++
		if pages > total+1 {
			t.Fatalf("List did not terminate: pageToken loop exceeded expected page count")
		}
		for _, b := range page {
			if got[b.ID] {
				t.Fatalf("binding %s returned twice across pages", b.ID)
			}
			got[b.ID] = true
		}
		if nextPageToken == "" {
			break
		}
		pageToken = nextPageToken
	}

	if len(got) != len(want) {
		t.Fatalf("got %d bindings, want %d", len(got), len(want))
	}
}

func TestRoleBindingRepository_StoresAndReadsBackAProjectAgentPrincipal(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "reader", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	const projectID = "00000000-0000-0000-0000-000000000010"
	agent := rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "00000000-0000-0000-0000-0000000000b1"}

	// Act
	if _, err := bindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: agent, RoleID: roleID}); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	got, err := bindings.ListByProject(ctx, projectID)

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || got[0].Principal != agent {
		t.Fatalf("project agent binding did not round trip: %+v", got)
	}
}

func TestRoleBindingRepository_DeleteUserAccessInProjects_RemovesBindingsAndGroupMembershipsOfThatUserOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)
	groups := repo.NewGroupRepository(pool)
	roleID, err := roles.Create(ctx, repo.Role{Type: "basic", Name: "viewer", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	const (
		inOrgA    = "00000000-0000-0000-0000-0000000000a1"
		inOrgA2   = "00000000-0000-0000-0000-0000000000a2"
		elsewhere = "00000000-0000-0000-0000-0000000000b1"
		leaving   = "00000000-0000-0000-0000-0000000000c1"
		staying   = "00000000-0000-0000-0000-0000000000c2"
	)
	user := func(id string) rbac.Principal { return rbac.Principal{Type: rbac.PrincipalUser, ID: id} }
	for _, b := range []rbac.RoleBinding{
		{ProjectID: inOrgA, Principal: user(leaving), RoleID: roleID},
		{ProjectID: elsewhere, Principal: user(leaving), RoleID: roleID},
		{ProjectID: inOrgA, Principal: user(staying), RoleID: roleID},
	} {
		if _, err := bindings.Create(ctx, b); err != nil {
			t.Fatalf("create binding: %v", err)
		}
	}
	groupID, err := groups.Create(ctx, inOrgA2, "team")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if err := groups.AddMember(ctx, groupID, user(leaving)); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if err := groups.AddMember(ctx, groupID, user(staying)); err != nil {
		t.Fatalf("add member: %v", err)
	}

	// Act
	affected, err := bindings.DeleteUserAccessInProjects(ctx, leaving, []string{inOrgA, inOrgA2})

	// Assert
	if err != nil {
		t.Fatalf("DeleteUserAccessInProjects: %v", err)
	}
	sort.Strings(affected)
	if want := []string{inOrgA, inOrgA2}; !reflect.DeepEqual(affected, want) {
		t.Fatalf("affected projects = %v, want %v", affected, want)
	}
	if got, _ := bindings.ListByProject(ctx, inOrgA); len(got) != 1 || got[0].Principal.ID != staying {
		t.Fatalf("project %s bindings = %+v, want only the staying user", inOrgA, got)
	}
	if got, _ := bindings.ListByProject(ctx, elsewhere); len(got) != 1 {
		t.Fatalf("a project outside the organization lost its binding: %+v", got)
	}
	ancestors, err := groups.ResolveAncestorGroupIDs(ctx, user(leaving))
	if err != nil || len(ancestors) != 0 {
		t.Fatalf("leaving user's groups = %v, %v; want none", ancestors, err)
	}
	if stay, _ := groups.ResolveAncestorGroupIDs(ctx, user(staying)); len(stay) != 1 {
		t.Fatalf("staying user's groups = %v, want 1", stay)
	}

	// A second run finds nothing to do.
	again, err := bindings.DeleteUserAccessInProjects(ctx, leaving, []string{inOrgA, inOrgA2})
	if err != nil || len(again) != 0 {
		t.Fatalf("second run = %v, %v; want nothing", again, err)
	}
}
