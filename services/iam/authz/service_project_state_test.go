package authz_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// fakeProjectStates is an in-memory double for repo.ProjectStateRepository.
type fakeProjectStates struct {
	byProject map[string]repo.ProjectState
	err       error
	calls     int
}

func (f *fakeProjectStates) Get(_ context.Context, projectID string) (repo.ProjectState, error) {
	f.calls++
	if f.err != nil {
		return repo.ProjectState{}, f.err
	}
	st, ok := f.byProject[projectID]
	if !ok {
		return repo.ProjectState{}, repo.ErrNotFound
	}
	return st, nil
}

const (
	keyView   = "application.view"
	keyDeploy = "application.deploy"
	keyDelete = "project.projects.delete"
)

// stateTestService grants alice every permission in project-a through one
// role, so any denial in these tests comes from the project's lifecycle state.
func stateTestService(states *fakeProjectStates, cache *fakeCache) *authz.Service {
	opts := []authz.Option{authz.WithProjectStates(states)}
	if cache != nil {
		opts = append(opts, authz.WithEffectivePermissionsCache(cache))
	}
	return authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-all"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-all": {ID: "role-all", Permissions: rbac.NewPermissionSet().WithBit(0).WithBit(1).WithBit(2)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: keyView, BitIndex: 0, Tier: rbac.TierReader},
			{PermissionKey: keyDeploy, BitIndex: 1, Tier: rbac.TierWriter},
			{PermissionKey: keyDelete, BitIndex: 2, Tier: rbac.TierAdmin},
		}},
		opts...,
	)
}

func statesOf(state string) *fakeProjectStates {
	return &fakeProjectStates{byProject: map[string]repo.ProjectState{projectA: {ProjectID: projectA, State: state, Version: 1}}}
}

func TestService_ProjectState_masksPermissionsPerLifecycleState(t *testing.T) {
	tests := []struct {
		name  string
		state *fakeProjectStates
		want  map[string]bool
	}{
		{"no recorded state is ACTIVE", &fakeProjectStates{}, map[string]bool{keyView: true, keyDeploy: true, keyDelete: true}},
		{"ACTIVE grants everything", statesOf("ACTIVE"), map[string]bool{keyView: true, keyDeploy: true, keyDelete: true}},
		{"DELETE_REQUESTED keeps reads and delete (undelete) only", statesOf("DELETE_REQUESTED"), map[string]bool{keyView: true, keyDeploy: false, keyDelete: true}},
		{"DELETING keeps the granted permissions so dependents can finish their cleanup", statesOf("DELETING"), map[string]bool{keyView: true, keyDeploy: true, keyDelete: true}},
		{"DELETED denies everything", statesOf("DELETED"), map[string]bool{keyView: false, keyDeploy: false, keyDelete: false}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			svc := stateTestService(tc.state, nil)

			// Act
			got, err := svc.CheckPermissions(context.Background(), projectA, alice, []string{keyView, keyDeploy, keyDelete})

			// Assert
			if err != nil {
				t.Fatalf("CheckPermissions: %v", err)
			}
			for key, want := range tc.want {
				if got[key] != want {
					t.Errorf("%s = %v, want %v", key, got[key], want)
				}
			}
		})
	}
}

func TestService_ProjectState_appliesToCheckPermissionAndListEffectivePermissions(t *testing.T) {
	// Arrange
	svc := stateTestService(statesOf("DELETE_REQUESTED"), nil)
	ctx := context.Background()

	// Act
	deploy, err1 := svc.CheckPermission(ctx, projectA, alice, keyDeploy)
	keys, _, err2 := svc.ListEffectivePermissions(ctx, projectA, alice)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("errors: %v, %v", err1, err2)
	}
	if deploy {
		t.Error("CheckPermission granted a write permission during DELETE_REQUESTED")
	}
	if len(keys) != 2 || keys[0] != keyView || keys[1] != keyDelete {
		t.Errorf("ListEffectivePermissions = %v, want [%s %s]", keys, keyView, keyDelete)
	}
}

func TestService_ProjectState_appliesToCheckPermissionForPrincipals(t *testing.T) {
	svc := stateTestService(statesOf("DELETED"), newFakeCache())

	got, err := svc.CheckPermissionForPrincipals(context.Background(), projectA, []rbac.Principal{alice}, keyView)

	if err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}
	if got[alice.ID] {
		t.Error("a DELETED project's principal was granted a permission")
	}
}

func TestService_ProjectState_cachesTheMaskedSetSoTheStateHoldsUntilInvalidated(t *testing.T) {
	// Arrange: fakeCache.Get reads store, Set writes sets; mirror sets into
	// store so the second call is an L2 hit.
	cache := newFakeCache()
	states := statesOf("DELETED")
	svc := stateTestService(states, cache)
	ctx := context.Background()

	// Act
	_, _ = svc.CheckPermission(ctx, projectA, alice, keyView)
	cached, ok := cache.sets[fakeCacheKey(projectA, alice)]

	// Assert: the masked (empty) set is what got cached.
	if !ok {
		t.Fatal("nothing was written to L2")
	}
	if !cached.IsEmpty() {
		t.Errorf("cached set %v, want empty for DELETED", cached.Bytes())
	}
}

func TestService_ProjectState_failsClosedWhenTheStateCannotBeRead(t *testing.T) {
	svc := stateTestService(&fakeProjectStates{err: errors.New("db down")}, nil)

	_, err := svc.CheckPermission(context.Background(), projectA, alice, keyView)

	if err == nil {
		t.Fatal("CheckPermission succeeded although the project state could not be read")
	}
}
