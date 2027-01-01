package authz_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// epochCache is an L2 double that, like the real one, serves an entry only
// while the project's generation is still the one the entry was written under.
type epochCache struct {
	current int64
	entries map[rbac.Principal]epochEntry
}

type epochEntry struct {
	effective rbac.Effective
	gen       cache.Generation
}

func (c *epochCache) Get(_ context.Context, _ string, p rbac.Principal) (rbac.Effective, bool, error) {
	e, ok := c.entries[p]
	if !ok || e.gen != cache.NewGeneration(c.current, 0) {
		return rbac.Effective{}, false, nil
	}
	return e.effective, true, nil
}

func (c *epochCache) Set(_ context.Context, _ string, p rbac.Principal, e rbac.Effective, gen cache.Generation) error {
	c.entries[p] = epochEntry{effective: e, gen: gen}
	return nil
}

func (c *epochCache) Generation(context.Context, string) (cache.Generation, error) {
	return cache.NewGeneration(c.current, 0), nil
}

// groupsHook runs onResolve while a principal's groups are being resolved.
type groupsHook struct {
	onResolve func(rbac.Principal)
}

func (g groupsHook) ResolveAncestorGroupIDs(_ context.Context, p rbac.Principal) ([]string, error) {
	g.onResolve(p)
	return nil, nil
}

func TestService_CheckPermissionForPrincipals_doesNotCacheBindingsRevokedDuringTheBatch(t *testing.T) {
	// Arrange: bob's binding is revoked, and the project's generation bumped,
	// after the batch has read the bindings but before it reaches bob.
	ctx := context.Background()
	l2 := &epochCache{entries: map[rbac.Principal]epochEntry{}}
	bindings := &fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
		projectA: {{ProjectID: projectA, Principal: bob, RoleID: "role-viewer"}},
	}}
	revoke := func(p rbac.Principal) {
		if p == alice {
			bindings.byProject = map[string][]rbac.RoleBinding{}
			l2.current++
		}
	}
	svc := authz.NewService(
		bindings,
		groupsHook{onResolve: revoke},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
		authz.WithEffectivePermissionsCache(l2),
	)
	if _, err := svc.CheckPermissionForPrincipals(ctx, projectA, []rbac.Principal{alice, bob}, "application.view"); err != nil {
		t.Fatalf("CheckPermissionForPrincipals: %v", err)
	}

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, bob, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if allowed {
		t.Fatal("revoked permission was served from the cache")
	}
}
