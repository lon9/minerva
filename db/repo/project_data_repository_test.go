package repo_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

const (
	deletedProjectID = "00000000-0000-0000-0000-0000000000d1"
	otherProjectID   = "00000000-0000-0000-0000-0000000000d2"
	memberUserID     = "00000000-0000-0000-0000-0000000000a1"
)

type projectDataFixture struct {
	pool          *pgxpool.Pool
	roles         *repo.RoleRepository
	bindings      *repo.RoleBindingRepository
	groups        *repo.GroupRepository
	accessRequest *repo.ProjectAccessRequestRepository
	sharedRoleID  string
}

func newProjectDataFixture(t *testing.T) projectDataFixture {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	sharedRoleID, err := roles.Create(context.Background(), repo.Role{Type: "basic", Name: "owner", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create shared role: %v", err)
	}
	return projectDataFixture{
		pool:          pool,
		roles:         roles,
		bindings:      repo.NewRoleBindingRepository(pool),
		groups:        repo.NewGroupRepository(pool),
		accessRequest: repo.NewProjectAccessRequestRepository(pool),
		sharedRoleID:  sharedRoleID,
	}
}

// seedProject creates one custom role, a group with a member, RoleBindings on
// both the shared basic role and the custom role, and an access request in
// projectID.
func (f projectDataFixture) seedProject(t *testing.T, projectID string) (customRoleID, groupID string) {
	t.Helper()
	ctx := context.Background()
	customRoleID, err := f.roles.Create(ctx, repo.Role{Type: "custom", ProjectID: &projectID, Name: "deployer", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create custom role: %v", err)
	}
	groupID, err = f.groups.Create(ctx, projectID, "devs")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: memberUserID}
	if err := f.groups.AddMember(ctx, groupID, user); err != nil {
		t.Fatalf("add member: %v", err)
	}
	for _, roleID := range []string{f.sharedRoleID, customRoleID} {
		if _, err := f.bindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: user, RoleID: roleID}); err != nil {
			t.Fatalf("create binding: %v", err)
		}
	}
	if _, err := f.accessRequest.Create(ctx, repo.ProjectAccessRequest{
		ProjectID: projectID, RequesterPrincipalType: rbac.PrincipalUser, RequesterPrincipalID: memberUserID,
		RequestedRoleID: f.sharedRoleID, Reason: "need access",
	}); err != nil {
		t.Fatalf("create access request: %v", err)
	}
	return customRoleID, groupID
}

func TestProjectDataRepository_DeleteAuthorizationData_RemovesOnlyThatProjectsRows(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newProjectDataFixture(t)
	customRoleID, groupID := f.seedProject(t, deletedProjectID)
	otherCustomRoleID, otherGroupID := f.seedProject(t, otherProjectID)
	data := repo.NewProjectDataRepository(f.pool)

	// Act
	err := data.DeleteAuthorizationData(ctx, deletedProjectID)

	// Assert
	if err != nil {
		t.Fatalf("DeleteAuthorizationData: %v", err)
	}
	if got, _ := f.bindings.ListByProject(ctx, deletedProjectID); len(got) != 0 {
		t.Errorf("role bindings left in deleted project: %+v", got)
	}
	if _, err := f.roles.GetByID(ctx, customRoleID); err == nil {
		t.Errorf("custom role %s left in deleted project", customRoleID)
	}
	if _, err := f.groups.GetByID(ctx, groupID); err == nil {
		t.Errorf("group %s left in deleted project", groupID)
	}
	if got, _, _ := f.accessRequest.ListByProject(ctx, deletedProjectID, 10, ""); len(got) != 0 {
		t.Errorf("access requests left in deleted project: %+v", got)
	}

	if got, _ := f.bindings.ListByProject(ctx, otherProjectID); len(got) != 2 {
		t.Errorf("other project's role bindings = %d, want 2", len(got))
	}
	if _, err := f.roles.GetByID(ctx, otherCustomRoleID); err != nil {
		t.Errorf("other project's custom role deleted: %v", err)
	}
	if members, _ := f.groups.ListMembers(ctx, otherGroupID); len(members) != 1 {
		t.Errorf("other project's group members = %d, want 1", len(members))
	}
	if got, _, _ := f.accessRequest.ListByProject(ctx, otherProjectID, 10, ""); len(got) != 1 {
		t.Errorf("other project's access requests = %d, want 1", len(got))
	}
	if _, err := f.roles.GetByID(ctx, f.sharedRoleID); err != nil {
		t.Errorf("shared basic role deleted: %v", err)
	}
}

func TestProjectDataRepository_DeleteAuthorizationData_IsIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newProjectDataFixture(t)
	f.seedProject(t, deletedProjectID)
	data := repo.NewProjectDataRepository(f.pool)
	if err := data.DeleteAuthorizationData(ctx, deletedProjectID); err != nil {
		t.Fatalf("first DeleteAuthorizationData: %v", err)
	}

	// Act
	err := data.DeleteAuthorizationData(ctx, deletedProjectID)

	// Assert
	if err != nil {
		t.Fatalf("second DeleteAuthorizationData: %v", err)
	}
}

func TestProjectDataRepository_DeleteAuthorizationData_RemovesBindingsGrantedToTheProjectsAgent(t *testing.T) {
	// Arrange: the other Project shares a resource with the deleted Project's
	// agent, and also with an unrelated agent that must survive.
	ctx := context.Background()
	f := newProjectDataFixture(t)
	f.seedProject(t, deletedProjectID)
	f.seedProject(t, otherProjectID)
	deletedAgent := rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: deletedProjectID}
	unrelatedAgent := rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "00000000-0000-0000-0000-0000000000d3"}
	for _, agent := range []rbac.Principal{deletedAgent, unrelatedAgent} {
		if _, err := f.bindings.Create(ctx, rbac.RoleBinding{ProjectID: otherProjectID, Principal: agent, RoleID: f.sharedRoleID}); err != nil {
			t.Fatalf("create agent binding: %v", err)
		}
	}
	data := repo.NewProjectDataRepository(f.pool)

	// Act
	err := data.DeleteAuthorizationData(ctx, deletedProjectID)

	// Assert
	if err != nil {
		t.Fatalf("DeleteAuthorizationData: %v", err)
	}
	got, _ := f.bindings.ListByProject(ctx, otherProjectID)
	var agents []rbac.Principal
	for _, b := range got {
		if b.Principal.Type == rbac.PrincipalProjectAgent {
			agents = append(agents, b.Principal)
		}
	}
	if len(agents) != 1 || agents[0] != unrelatedAgent {
		t.Errorf("agent bindings left in other project = %+v, want only the unrelated agent", agents)
	}
}
