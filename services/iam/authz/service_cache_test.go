package authz_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// fakeCache is an in-memory double for the L2 (Valkey) effective-permissions
// cache, so Service's cache-first resolution path can be unit tested without
// a real Valkey instance.
type fakeCache struct {
	store map[string]rbac.PermissionSet
	sets  map[string]rbac.PermissionSet
	// disabledStore/disabledSets carry the ServiceDisabled half of an entry
	// (ADR-0100); store/sets stay the Granted half so tests that only care
	// about granted permissions are unchanged.
	disabledStore map[string]rbac.PermissionSet
	disabledSets  map[string]rbac.PermissionSet
	getErr        error
	setErr        error
	// generationErr makes the epoch read fail; onGeneration runs when it is read.
	generationErr   error
	generationReads int
	onGeneration    func()
	generation      cache.Generation
}

func newFakeCache() *fakeCache {
	return &fakeCache{
		store:         map[string]rbac.PermissionSet{},
		sets:          map[string]rbac.PermissionSet{},
		disabledStore: map[string]rbac.PermissionSet{},
		disabledSets:  map[string]rbac.PermissionSet{},
	}
}

func fakeCacheKey(projectID string, principal rbac.Principal) string {
	return fmt.Sprintf("%s:%d:%s", projectID, principal.Type, principal.ID)
}

func (f *fakeCache) Get(_ context.Context, projectID string, principal rbac.Principal) (rbac.Effective, bool, error) {
	if f.getErr != nil {
		return rbac.Effective{}, false, f.getErr
	}
	key := fakeCacheKey(projectID, principal)
	ps, ok := f.store[key]
	return rbac.Effective{Granted: ps, ServiceDisabled: f.disabledStore[key]}, ok, nil
}

func (f *fakeCache) Generation(context.Context, string) (cache.Generation, error) {
	f.generationReads++
	if f.onGeneration != nil {
		f.onGeneration()
	}
	return f.generation, f.generationErr
}

func (f *fakeCache) Set(_ context.Context, projectID string, principal rbac.Principal, e rbac.Effective, _ cache.Generation) error {
	if f.setErr != nil {
		return f.setErr
	}
	key := fakeCacheKey(projectID, principal)
	f.sets[key] = e.Granted
	f.disabledSets[key] = e.ServiceDisabled
	return nil
}

// errMustNotBeCalled makes a repo fake fail loudly if Service ever calls it,
// so a passing test proves the L3 path was skipped entirely on a cache hit.
var errMustNotBeCalled = errors.New("L3 repository must not be called on a cache hit")

func TestService_CheckPermission_cacheHitSkipsPostgresEntirely(t *testing.T) {
	// Arrange: the cache already holds alice's effective permissions for
	// project-a, so Service must answer from L2 without touching any of the
	// L3 repositories (each configured to error if invoked).
	ctx := context.Background()
	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(1)

	svc := authz.NewService(
		&fakeRoleBindings{err: errMustNotBeCalled},
		&fakeGroups{err: errMustNotBeCalled},
		&fakeRoles{err: errMustNotBeCalled},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.deploy", BitIndex: 1},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.deploy")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to be granted from the L2 cache")
	}
}

func TestService_CheckPermission_cacheMissFallsThroughToPostgresAndWritesBack(t *testing.T) {
	// Arrange: the cache starts empty, so Service must recompute from the L3
	// repositories and write the result back to the cache (design doc 6.3
	// step 5) before returning.
	ctx := context.Background()
	cache := newFakeCache()

	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to be granted via direct role binding")
	}
	written, ok := cache.sets[fakeCacheKey(projectA, alice)]
	if !ok {
		t.Fatal("expected the recomputed effective permissions to be written back to the cache")
	}
	want := rbac.NewPermissionSet().WithBit(0)
	if !bytes.Equal(written.Bytes(), want.Bytes()) {
		t.Fatalf("cached bitmask = %v, want %v", written.Bytes(), want.Bytes())
	}
}

func TestService_CheckPermission_cacheGetErrorFallsThroughToPostgres(t *testing.T) {
	// Arrange: L2 (Valkey) is unreachable. Per design doc 6.3/6.6, this must
	// not fail closed on its own - Service falls through to L3 (Postgres,
	// source of truth) and still answers correctly.
	ctx := context.Background()
	cache := newFakeCache()
	cache.getErr = errors.New("valkey: connection refused")

	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("expected a cache read error to be absorbed, not propagated: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to still be granted via the L3 fallback")
	}
}

func TestService_CheckPermission_cacheSetErrorDoesNotFailRequest(t *testing.T) {
	// Arrange: the cache write-back fails (e.g. Valkey unreachable). This is a
	// best-effort optimization, not part of the fail-closed authorization
	// path, so the request must still succeed.
	ctx := context.Background()
	cache := newFakeCache()
	cache.setErr = errors.New("valkey: connection refused")

	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{
			{PermissionKey: "application.view", BitIndex: 0},
		}},
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	allowed, err := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if err != nil {
		t.Fatalf("expected a cache write error to be absorbed, not propagated: %v", err)
	}
	if !allowed {
		t.Fatal("expected permission to still be granted despite the cache write failure")
	}
}

// epochOrderBindings records how many L2 epoch reads had happened when L3
// was first read.
type epochOrderBindings struct {
	fakeRoleBindings
	l2                 *fakeCache
	epochReadsAtListed int
}

func (f *epochOrderBindings) ListByProject(ctx context.Context, projectID string) ([]rbac.RoleBinding, error) {
	f.epochReadsAtListed = f.l2.generationReads
	return f.fakeRoleBindings.ListByProject(ctx, projectID)
}

func TestService_CheckPermission_readsTheL2EpochBeforeReadingPostgres(t *testing.T) {
	// Arrange: an invalidation that lands after the L3 read must be able to
	// reject the write-back, which only works if the epoch was read first.
	l2 := newFakeCache()
	bindings := &epochOrderBindings{l2: l2}
	svc := authz.NewService(
		bindings,
		&fakeGroups{},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
		authz.WithEffectivePermissionsCache(l2),
	)

	// Act
	if _, err := svc.CheckPermission(context.Background(), projectA, alice, "application.view"); err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}

	// Assert
	if bindings.epochReadsAtListed != 1 {
		t.Fatalf("epoch reads when L3 was first read = %d, want 1", bindings.epochReadsAtListed)
	}
}

func TestService_CheckPermission_doesNotWriteBackWhenTheL2EpochCannotBeRead(t *testing.T) {
	// Arrange
	l2 := newFakeCache()
	l2.generationErr = errors.New("valkey down")
	svc := authz.NewService(
		&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{
			projectA: {{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"}},
		}},
		&fakeGroups{},
		&fakeRoles{byID: map[string]repo.Role{
			"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet().WithBit(0)},
		}},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
		authz.WithEffectivePermissionsCache(l2),
	)

	// Act
	allowed, err := svc.CheckPermission(context.Background(), projectA, alice, "application.view")

	// Assert: the decision still comes from L3; nothing unversioned is cached.
	if err != nil || !allowed {
		t.Fatalf("CheckPermission = %v, %v; want allowed from L3", allowed, err)
	}
	if len(l2.sets) != 0 {
		t.Fatalf("wrote %d entries to L2 without a known epoch", len(l2.sets))
	}
}
