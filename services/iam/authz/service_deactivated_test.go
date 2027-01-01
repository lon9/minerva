package authz_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

type fakeDeactivated struct {
	ids   []string
	err   error
	calls int
}

func (f *fakeDeactivated) ListDeactivatedUserIDs(context.Context) ([]string, error) {
	f.calls++
	return f.ids, f.err
}

func deactivatedTestService(d *fakeDeactivated, now func() time.Time, cache *fakeCache) *authz.Service {
	opts := []authz.Option{authz.WithDeactivatedUsers(d), authz.WithClock(now)}
	if cache != nil {
		opts = append(opts, authz.WithEffectivePermissionsCache(cache))
	}
	return authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-all"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{"role-all": {ID: "role-all", Permissions: rbac.NewPermissionSet().WithBit(0)}}},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: keyView, BitIndex: 0, Tier: rbac.TierReader}}},
		opts...,
	)
}

func TestService_DeactivatedUser_isDeniedEvenWhenTheEffectivePermissionsAreCached(t *testing.T) {
	// Arrange
	clock := time.Unix(1000, 0)
	d := &fakeDeactivated{}
	cache := newFakeCache()
	svc := deactivatedTestService(d, func() time.Time { return clock }, cache)
	ctx := context.Background()
	if ok, err := svc.CheckPermission(ctx, projectA, alice, keyView); err != nil || !ok {
		t.Fatalf("before deactivation: allowed=%v err=%v", ok, err)
	}

	// Act: alice is deactivated and the cached set of deactivated users expires.
	d.ids = []string{alice.ID}
	clock = clock.Add(time.Minute)
	ok, err := svc.CheckPermission(ctx, projectA, alice, keyView)

	// Assert
	if err != nil || ok {
		t.Fatalf("after deactivation: allowed=%v err=%v, want denied", ok, err)
	}
	perms, err := svc.CheckPermissions(ctx, projectA, alice, []string{keyView})
	if err != nil || perms[keyView] {
		t.Fatalf("CheckPermissions: %v err=%v, want denied", perms, err)
	}
	got, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice}, keyView)
	if err != nil || got[alice.ID] {
		t.Fatalf("CheckPermissionForPrincipals: %v err=%v, want denied", got, err)
	}
	eff, _, err := svc.ListEffectivePermissions(ctx, projectA, alice)
	if err != nil || len(eff) != 0 {
		t.Fatalf("ListEffectivePermissions: %v err=%v, want none", eff, err)
	}
}

func TestService_DeactivatedUser_doesNotAffectServiceAccountsWithTheSameID(t *testing.T) {
	d := &fakeDeactivated{ids: []string{alice.ID}}
	svc := deactivatedTestService(d, time.Now, nil)
	sa := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: alice.ID}
	svc2 := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{projectA: {{ProjectID: projectA, Principal: sa, RoleID: "role-all"}}}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{"role-all": {ID: "role-all", Permissions: rbac.NewPermissionSet().WithBit(0)}}},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: keyView, BitIndex: 0, Tier: rbac.TierReader}}},
		authz.WithDeactivatedUsers(d),
	)
	_ = svc
	ok, err := svc2.CheckPermission(context.Background(), projectA, sa, keyView)
	if err != nil || !ok {
		t.Fatalf("service account allowed=%v err=%v, want allowed", ok, err)
	}
}

func TestService_DeactivatedUser_failsClosedWhenTheListCannotBeRead(t *testing.T) {
	d := &fakeDeactivated{err: errors.New("postgres down")}
	svc := deactivatedTestService(d, time.Now, nil)
	ok, err := svc.CheckPermission(context.Background(), projectA, alice, keyView)
	if err == nil || ok {
		t.Fatalf("allowed=%v err=%v, want an error", ok, err)
	}
}

func TestService_DeactivatedUser_listIsCachedBriefly(t *testing.T) {
	clock := time.Unix(1000, 0)
	d := &fakeDeactivated{}
	svc := deactivatedTestService(d, func() time.Time { return clock }, nil)
	for i := 0; i < 3; i++ {
		if _, err := svc.CheckPermission(context.Background(), projectA, alice, keyView); err != nil {
			t.Fatal(err)
		}
	}
	if d.calls != 1 {
		t.Fatalf("list read %d times within the TTL, want 1", d.calls)
	}
}
