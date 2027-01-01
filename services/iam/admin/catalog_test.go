package admin_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakePermissions is an in-memory double for the repo.PermissionRepository
// methods admin.CatalogService needs, so RegisterPermission's idempotency,
// bit_index assignment, and tier-update logic can be unit tested without a
// database.
type fakePermissions struct {
	byServiceKey map[string]int
	tierByKey    map[string]rbac.Tier
	next         int
}

func newFakePermissions() *fakePermissions {
	return &fakePermissions{byServiceKey: map[string]int{}, tierByKey: map[string]rbac.Tier{}}
}

func (f *fakePermissions) GetBitIndex(_ context.Context, service, permissionKey string) (int, bool, error) {
	idx, ok := f.byServiceKey[service+"/"+permissionKey]
	return idx, ok, nil
}

func (f *fakePermissions) NextBitIndex(_ context.Context) (int, error) {
	return f.next, nil
}

func (f *fakePermissions) Create(_ context.Context, service, permissionKey string, bitIndex int, tier rbac.Tier) (string, error) {
	f.byServiceKey[service+"/"+permissionKey] = bitIndex
	f.tierByKey[service+"/"+permissionKey] = tier
	if bitIndex >= f.next {
		f.next = bitIndex + 1
	}
	return fmt.Sprintf("perm-%d", bitIndex), nil
}

func (f *fakePermissions) UpdateTier(_ context.Context, service, permissionKey string, tier rbac.Tier) error {
	key := service + "/" + permissionKey
	if _, ok := f.byServiceKey[key]; !ok {
		return repo.ErrNotFound
	}
	f.tierByKey[key] = tier
	return nil
}

func (f *fakePermissions) List(_ context.Context) ([]rbac.CatalogEntry, error) {
	entries := make([]rbac.CatalogEntry, 0, len(f.byServiceKey))
	for svcKey, idx := range f.byServiceKey {
		svc, key, _ := strings.Cut(svcKey, "/")
		entries = append(entries, rbac.CatalogEntry{Service: svc, PermissionKey: key, BitIndex: idx, Tier: f.tierByKey[svcKey]})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].BitIndex < entries[j].BitIndex })
	return entries, nil
}

// fakeRoles is an in-memory double for the repo.RoleRepository methods
// admin.CatalogService needs, so the upsert-by-name logic behind
// RegisterPredefinedRole and the tier-based recompute behind RegisterPermission
// can be unit tested without a database. It pre-seeds the three basic roles
// (scout/tactician/strategos) with an empty permission set, mirroring the real
// invariant ADR-0028's migration guarantees: recomputeBasicRolePermissions
// always finds them by name.
type fakeRoles struct {
	byName map[string]repo.Role
	nextID int
}

func newFakeRoles() *fakeRoles {
	r := &fakeRoles{byName: map[string]repo.Role{}}
	for _, name := range admin.BasicRoleNames {
		r.byName[name] = repo.Role{ID: "seeded-" + name, Type: "basic", Name: name, Permissions: rbac.NewPermissionSet()}
	}
	return r
}

func (f *fakeRoles) GetByName(_ context.Context, name string) (repo.Role, error) {
	r, ok := f.byName[name]
	if !ok {
		return repo.Role{}, repo.ErrNotFound
	}
	return r, nil
}

func (f *fakeRoles) Create(_ context.Context, role repo.Role) (string, error) {
	f.nextID++
	role.ID = fmt.Sprintf("role-%d", f.nextID)
	f.byName[role.Name] = role
	return role.ID, nil
}

func (f *fakeRoles) UpdatePermissions(_ context.Context, id string, permissions rbac.PermissionSet) error {
	for name, r := range f.byName {
		if r.ID == id {
			r.Permissions = permissions
			f.byName[name] = r
			return nil
		}
	}
	return repo.ErrNotFound
}

// fakePermissionCache is an in-memory double for the L2 effective-permissions
// cache invalidation admin.CatalogService needs: it only records how many
// times InvalidateAll was called (and can be made to fail on demand), since
// RegisterPermission never reads cache state itself.
type fakePermissionCache struct {
	invalidateAllCalls int
	err                error
	fingerprints       map[string]string
}

func (f *fakePermissionCache) RoleFingerprint(_ context.Context, roleID string) (string, error) {
	return f.fingerprints[roleID], nil
}

func (f *fakePermissionCache) SetRoleFingerprint(_ context.Context, roleID, fingerprint string) error {
	if f.fingerprints == nil {
		f.fingerprints = map[string]string{}
	}
	f.fingerprints[roleID] = fingerprint
	return nil
}

func (f *fakePermissionCache) InvalidateAll(context.Context) error {
	f.invalidateAllCalls++
	return f.err
}

func TestCatalogService_RegisterPermission_assignsSequentialBitIndex(t *testing.T) {
	// Arrange
	ctx := context.Background()
	perms := newFakePermissions()
	svc := admin.NewCatalogService(perms, newFakeRoles())

	// Act
	err1 := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierAdmin)
	err2 := svc.RegisterPermission(ctx, "iam", "user.list", rbac.TierAdmin)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	idx0, ok0, _ := perms.GetBitIndex(ctx, "iam", "user.get")
	idx1, ok1, _ := perms.GetBitIndex(ctx, "iam", "user.list")
	if !ok0 || idx0 != 0 {
		t.Fatalf("expected user.get at bit 0, got (%d, %v)", idx0, ok0)
	}
	if !ok1 || idx1 != 1 {
		t.Fatalf("expected user.list at bit 1, got (%d, %v)", idx1, ok1)
	}
}

func TestCatalogService_RegisterPermission_isIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	perms := newFakePermissions()
	svc := admin.NewCatalogService(perms, newFakeRoles())
	if err := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierAdmin); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := svc.RegisterPermission(ctx, "iam", "user.list", rbac.TierAdmin); err != nil {
		t.Fatalf("register a second, different permission: %v", err)
	}

	// Act: re-register the first permission again
	err := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierAdmin)

	// Assert: no error, and its bit_index was not reassigned to 2
	if err != nil {
		t.Fatalf("re-register: %v", err)
	}
	idx, ok, _ := perms.GetBitIndex(ctx, "iam", "user.get")
	if !ok || idx != 0 {
		t.Fatalf("expected user.get to keep bit 0, got (%d, %v)", idx, ok)
	}
}

func TestCatalogService_RegisterPermission_rejectsEmptyServiceOrKey(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles())

	// Act + Assert
	if err := svc.RegisterPermission(ctx, "", "user.get", rbac.TierAdmin); err == nil {
		t.Fatal("expected error for empty service")
	}
	if err := svc.RegisterPermission(ctx, "iam", "", rbac.TierAdmin); err == nil {
		t.Fatal("expected error for empty permission_key")
	}
}

func TestCatalogService_RegisterPermission_reRegisteringWithADifferentTierUpdatesItWithoutTouchingBitIndex(t *testing.T) {
	// Arrange
	ctx := context.Background()
	perms := newFakePermissions()
	svc := admin.NewCatalogService(perms, newFakeRoles())
	if err := svc.RegisterPermission(ctx, "project", "project.read", rbac.TierAdmin); err != nil {
		t.Fatalf("first register: %v", err)
	}

	// Act: the service reclassifies its own key to a lower tier
	if err := svc.RegisterPermission(ctx, "project", "project.read", rbac.TierReader); err != nil {
		t.Fatalf("re-register with new tier: %v", err)
	}

	// Assert
	idx, ok, _ := perms.GetBitIndex(ctx, "project", "project.read")
	if !ok || idx != 0 {
		t.Fatalf("expected bit_index to stay 0, got (%d, %v)", idx, ok)
	}
	if perms.tierByKey["project/project.read"] != rbac.TierReader {
		t.Fatalf("expected tier to update to reader, got %v", perms.tierByKey["project/project.read"])
	}
}

// TestCatalogService_RegisterPermission_recomputesBasicRolesFromTier is the
// core ADR-0029 guarantee: the scout/tactician/strategos basic roles are
// always derived from the full catalog's tiers, cumulatively (scout subset
// of tactician subset of strategos).
func TestCatalogService_RegisterPermission_recomputesBasicRolesFromTier(t *testing.T) {
	ctx := context.Background()
	roles := newFakeRoles()
	svc := admin.NewCatalogService(newFakePermissions(), roles)

	if err := svc.RegisterPermission(ctx, "project", "project.read", rbac.TierReader); err != nil {
		t.Fatalf("register reader key: %v", err)
	}
	if err := svc.RegisterPermission(ctx, "project", "project.delete", rbac.TierWriter); err != nil {
		t.Fatalf("register writer key: %v", err)
	}
	if err := svc.RegisterPermission(ctx, "iam", "iam.rolebindings.create", rbac.TierAdmin); err != nil {
		t.Fatalf("register admin key: %v", err)
	}

	scout, _ := roles.GetByName(ctx, "scout")
	if !scout.Permissions.HasBit(0) || scout.Permissions.HasBit(1) || scout.Permissions.HasBit(2) {
		t.Fatalf("scout should only have the reader-tier bit, got %+v", scout.Permissions)
	}
	tactician, _ := roles.GetByName(ctx, "tactician")
	if !tactician.Permissions.HasBit(0) || !tactician.Permissions.HasBit(1) || tactician.Permissions.HasBit(2) {
		t.Fatalf("tactician should have reader+writer bits, got %+v", tactician.Permissions)
	}
	strategos, _ := roles.GetByName(ctx, "strategos")
	if !strategos.Permissions.HasBit(0) || !strategos.Permissions.HasBit(1) || !strategos.Permissions.HasBit(2) {
		t.Fatalf("strategos should have all three bits, got %+v", strategos.Permissions)
	}
}

// TestCatalogService_RegisterPermission_notificationReceiveKeyAtReaderTierReachesBasicRoles
// confirms notification-service-design.md 4.2's design claim for Phase 6
// (docs/todo/notification-service-implementation-todo.md): a source service's
// "<service>.notifications.receive" permission_key is not special-cased
// anywhere in IAM - registering it at tier=reader through the exact same
// ADR-0029 RegisterPermission/DescribeCatalog path as any other permission_key
// is what makes "anyone who can already access the Project also receives its
// notifications by default" fall out for free, with no notification-specific
// registration procedure.
func TestCatalogService_RegisterPermission_notificationReceiveKeyAtReaderTierReachesBasicRoles(t *testing.T) {
	ctx := context.Background()
	roles := newFakeRoles()
	svc := admin.NewCatalogService(newFakePermissions(), roles)

	if err := svc.RegisterPermission(ctx, "project", "project.notifications.receive", rbac.TierReader); err != nil {
		t.Fatalf("register notification receive key: %v", err)
	}

	for _, name := range []string{"scout", "tactician", "strategos"} {
		role, err := roles.GetByName(ctx, name)
		if err != nil {
			t.Fatalf("get %q: %v", name, err)
		}
		if !role.Permissions.HasBit(0) {
			t.Fatalf("%q should carry the reader-tier notifications.receive bit, got %+v", name, role.Permissions)
		}
	}
}

// TestCatalogService_RegisterPermission_recomputeIsOrderIndependent guards
// the exact bug ADR-0029 fixes: registering the same set of permission_keys
// in a different order (simulating two independent services' seed jobs
// running in either order) must converge on the same basic-role permission
// sets, unlike the old RegisterBasicRole(name, explicit keys) design, which
// overwrote a role's whole permission set and so silently discarded
// whichever service registered last.
func TestCatalogService_RegisterPermission_recomputeIsOrderIndependent(t *testing.T) {
	ctx := context.Background()

	// permission_key -> bit_index assignment is itself order-dependent by
	// design (design doc 9: sequential, unreserved allocation), so bit
	// positions legitimately differ between the two runs below - what must
	// be order-independent is which permission_keys end up granted, which
	// permissionKeysOf below checks by translating each fake's own catalog
	// back to strings rather than comparing raw bitmask bytes.
	permsForward := newFakePermissions()
	rolesForward := newFakeRoles()
	svcForward := admin.NewCatalogService(permsForward, rolesForward)
	if err := svcForward.RegisterPermission(ctx, "iam", "iam.rolebindings.create", rbac.TierAdmin); err != nil {
		t.Fatalf("iam seed: %v", err)
	}
	if err := svcForward.RegisterPermission(ctx, "project", "project.read", rbac.TierReader); err != nil {
		t.Fatalf("project seed: %v", err)
	}

	permsReverse := newFakePermissions()
	rolesReverse := newFakeRoles()
	svcReverse := admin.NewCatalogService(permsReverse, rolesReverse)
	if err := svcReverse.RegisterPermission(ctx, "project", "project.read", rbac.TierReader); err != nil {
		t.Fatalf("project seed: %v", err)
	}
	if err := svcReverse.RegisterPermission(ctx, "iam", "iam.rolebindings.create", rbac.TierAdmin); err != nil {
		t.Fatalf("iam seed: %v", err)
	}

	permissionKeysOf := func(perms *fakePermissions, role repo.Role) []string {
		entries, err := perms.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		catalog, err := rbac.NewCatalog(entries)
		if err != nil {
			t.Fatalf("NewCatalog: %v", err)
		}
		return catalog.Keys(role.Permissions)
	}

	forwardStrategos, _ := rolesForward.GetByName(ctx, "strategos")
	reverseStrategos, _ := rolesReverse.GetByName(ctx, "strategos")
	forwardStrategosKeys := permissionKeysOf(permsForward, forwardStrategos)
	reverseStrategosKeys := permissionKeysOf(permsReverse, reverseStrategos)
	if !slices.Equal(forwardStrategosKeys, reverseStrategosKeys) {
		t.Fatalf("strategos permission_keys depend on registration order: forward=%v reverse=%v", forwardStrategosKeys, reverseStrategosKeys)
	}

	forwardScout, _ := rolesForward.GetByName(ctx, "scout")
	reverseScout, _ := rolesReverse.GetByName(ctx, "scout")
	forwardScoutKeys := permissionKeysOf(permsForward, forwardScout)
	reverseScoutKeys := permissionKeysOf(permsReverse, reverseScout)
	if !slices.Equal(forwardScoutKeys, reverseScoutKeys) {
		t.Fatalf("scout permission_keys depend on registration order: forward=%v reverse=%v", forwardScoutKeys, reverseScoutKeys)
	}
}

// TestCatalogService_RegisterPermission_invalidatesL2CacheAfterRecompute
// guards the exact gap that let a project's Owner end up stuck with stale
// permissions: recomputeBasicRolePermissions changes a basic role's
// permission_bitmask in place, so every existing RoleBinding to that role -
// across every project - is affected, but nothing narrower than "the whole
// L2 cache" can express that (unlike RoleBinding/group_members changes,
// which InvalidateProject already handles per-project). Without this,
// registering a new service's permission catalog after a principal's
// effective permissions were already cached leaves that principal denied
// for the new permission_keys until an unrelated RoleBinding/group_members
// change happens to invalidate the entry.
func TestCatalogService_RegisterPermission_invalidatesL2CacheAfterRecompute(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cache := &fakePermissionCache{}
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles(), admin.WithCacheInvalidation(cache))

	// Act
	if err := svc.RegisterPermission(ctx, "project", "project.read", rbac.TierReader); err != nil {
		t.Fatalf("RegisterPermission: %v", err)
	}

	// Assert
	if cache.invalidateAllCalls != 1 {
		t.Fatalf("expected InvalidateAll to be called once, got %d", cache.invalidateAllCalls)
	}
}

// TestCatalogService_RegisterPermission_withoutCacheOptionStillSucceeds
// guards WithCacheInvalidation's optionality: every existing caller that
// constructs a CatalogService with just (permissions, roles) - including
// -seed-iam-permissions running before Valkey is reachable - must keep
// working unchanged, invalidation simply becomes a no-op.
func TestCatalogService_RegisterPermission_withoutCacheOptionStillSucceeds(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles())

	// Act
	err := svc.RegisterPermission(ctx, "project", "project.read", rbac.TierReader)

	// Assert
	if err != nil {
		t.Fatalf("RegisterPermission without a cache configured should still succeed: %v", err)
	}
}

// TestCatalogService_RegisterPermission_propagatesCacheInvalidationErrors
// ensures a Valkey failure during invalidation surfaces to the caller rather
// than being swallowed - silently leaving stale cache entries in place would
// recreate exactly the bug this cache wiring exists to fix.
func TestCatalogService_RegisterPermission_propagatesCacheInvalidationErrors(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cache := &fakePermissionCache{err: errors.New("simulated valkey failure")}
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles(), admin.WithCacheInvalidation(cache))

	// Act
	err := svc.RegisterPermission(ctx, "project", "project.read", rbac.TierReader)

	// Assert
	if err == nil {
		t.Fatal("expected the injected cache invalidation error to propagate")
	}
}

func TestCatalogService_RegisterPredefinedRole_createsRoleFromPermissionKeys(t *testing.T) {
	// Arrange
	ctx := context.Background()
	perms := newFakePermissions()
	svc := admin.NewCatalogService(perms, newFakeRoles())
	if err := svc.RegisterPermission(ctx, "application", "application.view", rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}

	// Act
	role, err := svc.RegisterPredefinedRole(ctx, "roles/application.viewer", []string{"application.view"})

	// Assert
	if err != nil {
		t.Fatalf("RegisterPredefinedRole: %v", err)
	}
	if role.Type != "predefined" || role.Name != "roles/application.viewer" {
		t.Fatalf("unexpected role: %+v", role)
	}
	if !role.Permissions.HasBit(0) {
		t.Fatalf("expected application.view's bit to be set")
	}
}

func TestCatalogService_RegisterPredefinedRole_isIdempotentAndOverwritesOnReRegister(t *testing.T) {
	// Arrange: same name registered twice with a different permission_keys
	// list must overwrite the bitmask in place (proto: "同名なら冪等に上書きする").
	ctx := context.Background()
	perms := newFakePermissions()
	svc := admin.NewCatalogService(perms, newFakeRoles())
	if err := svc.RegisterPermission(ctx, "application", "application.view", rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}
	if err := svc.RegisterPermission(ctx, "application", "application.deploy", rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}
	first, err := svc.RegisterPredefinedRole(ctx, "roles/application.editor", []string{"application.view"})
	if err != nil {
		t.Fatalf("first register: %v", err)
	}

	// Act: re-register under the same name with an additional permission
	second, err := svc.RegisterPredefinedRole(ctx, "roles/application.editor", []string{"application.view", "application.deploy"})

	// Assert: same role id, updated bitmask
	if err != nil {
		t.Fatalf("second register: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected re-registration to reuse role id %q, got %q", first.ID, second.ID)
	}
	if !second.Permissions.HasBit(0) || !second.Permissions.HasBit(1) {
		t.Fatalf("expected both bits set after overwrite, got %+v", second.Permissions)
	}
}

// TestCatalogService_RegisterPredefinedRole_invalidatesL2CacheOnOverwrite
// guards the same bug class TestCatalogService_RegisterPermission_invalidatesL2CacheAfterRecompute
// fixes for basic roles, but on RegisterPredefinedRole's overwrite branch:
// a predefined role's permission_bitmask, like a basic role's, is shared by
// every RoleBinding pointing at it across every project, so re-registering
// it with a changed permission_keys list (a service's catalog bootstrap
// picking up a new key, RegisterCatalog -> RegisterPredefinedRole) must
// invalidate the whole L2 cache too - this path updates roles.UpdatePermissions
// directly and never goes through recomputeBasicRolePermissions.
func TestCatalogService_RegisterPredefinedRole_invalidatesL2CacheOnOverwrite(t *testing.T) {
	// Arrange
	ctx := context.Background()
	perms := newFakePermissions()
	cache := &fakePermissionCache{}
	svc := admin.NewCatalogService(perms, newFakeRoles(), admin.WithCacheInvalidation(cache))
	if err := svc.RegisterPermission(ctx, "application", "application.view", rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}
	if _, err := svc.RegisterPredefinedRole(ctx, "roles/application.editor", []string{"application.view"}); err != nil {
		t.Fatalf("first register: %v", err)
	}
	invalidateAllCallsAfterFirstRegister := cache.invalidateAllCalls

	// Act: re-register under the same name (the overwrite branch)
	if _, err := svc.RegisterPredefinedRole(ctx, "roles/application.editor", []string{"application.view"}); err != nil {
		t.Fatalf("second register: %v", err)
	}

	// Assert
	if cache.invalidateAllCalls <= invalidateAllCallsAfterFirstRegister {
		t.Fatalf("expected the overwrite to invalidate the L2 cache too: calls before=%d after=%d", invalidateAllCallsAfterFirstRegister, cache.invalidateAllCalls)
	}
}

// TestCatalogService_RegisterPredefinedRole_propagatesCacheInvalidationErrorsOnOverwrite
// mirrors TestCatalogService_RegisterPermission_propagatesCacheInvalidationErrors
// for the overwrite path: a Valkey failure here must surface too, not be
// swallowed.
func TestCatalogService_RegisterPredefinedRole_propagatesCacheInvalidationErrorsOnOverwrite(t *testing.T) {
	// Arrange
	ctx := context.Background()
	perms := newFakePermissions()
	cache := &fakePermissionCache{}
	svc := admin.NewCatalogService(perms, newFakeRoles(), admin.WithCacheInvalidation(cache))
	if err := svc.RegisterPermission(ctx, "application", "application.view", rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}
	if _, err := svc.RegisterPredefinedRole(ctx, "roles/application.editor", []string{"application.view"}); err != nil {
		t.Fatalf("first register: %v", err)
	}
	cache.err = errors.New("simulated valkey failure")

	// Act
	_, err := svc.RegisterPredefinedRole(ctx, "roles/application.editor", []string{"application.view"})

	// Assert
	if err == nil {
		t.Fatal("expected the injected cache invalidation error to propagate on overwrite")
	}
}

func TestCatalogService_RegisterPredefinedRole_unknownPermissionKeyReturnsError(t *testing.T) {
	// Arrange
	ctx := context.Background()
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles())

	// Act
	_, err := svc.RegisterPredefinedRole(ctx, "roles/application.viewer", []string{"application.unknown"})

	// Assert
	if err == nil {
		t.Fatal("expected error for unknown permission_key")
	}
}

func TestCatalogService_RegisterPredefinedRole_rejectsNameReusedAcrossRoleTypes(t *testing.T) {
	// Arrange: "strategos" already exists as a basic role (fakeRoles
	// pre-seeds it, mirroring ADR-0028/this rename's migration-guaranteed
	// rows) - registering a predefined role under the same name must be
	// rejected (idx_roles_global_name makes name globally unique across
	// basic+predefined, design doc 5).
	ctx := context.Background()
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles())

	// Act
	_, err := svc.RegisterPredefinedRole(ctx, "strategos", nil)

	// Assert
	if err == nil {
		t.Fatal("expected conflict error when the name already exists as a different role type")
	}
	if !errors.Is(err, admin.ErrRoleTypeConflict) {
		t.Fatalf("expected admin.ErrRoleTypeConflict, got %v", err)
	}
}

func TestCatalogService_GetRoleByName_resolvesSeededBasicRole(t *testing.T) {
	ctx := context.Background()
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles())

	role, err := svc.GetRoleByName(ctx, "strategos")
	if err != nil {
		t.Fatalf("GetRoleByName: %v", err)
	}
	if role.Type != "basic" || role.Name != "strategos" {
		t.Fatalf("unexpected role: %+v", role)
	}
}

func TestCatalogService_RegisterCatalog_registersPermissionsAndPredefinedRoles(t *testing.T) {
	ctx := context.Background()
	perms := newFakePermissions()
	roles := newFakeRoles()
	svc := admin.NewCatalogService(perms, roles)

	err := svc.RegisterCatalog(ctx, "project", []rbac.PermissionSpec{
		{Key: "project.read", Tier: rbac.TierReader},
		{Key: "project.delete", Tier: rbac.TierWriter},
	}, []rbac.PredefinedRoleSpec{
		{Name: "roles/project.viewer", PermissionKeys: []string{"project.read"}},
	})
	if err != nil {
		t.Fatalf("RegisterCatalog: %v", err)
	}

	if _, ok, _ := perms.GetBitIndex(ctx, "project", "project.read"); !ok {
		t.Fatal("expected project.read to be registered")
	}
	predefined, err := roles.GetByName(ctx, "roles/project.viewer")
	if err != nil {
		t.Fatalf("expected roles/project.viewer to be registered: %v", err)
	}
	if predefined.Type != "predefined" {
		t.Fatalf("expected predefined role type, got %q", predefined.Type)
	}
	scout, _ := roles.GetByName(ctx, "scout")
	if !scout.Permissions.HasBit(0) {
		t.Fatal("expected scout basic role to have picked up project.read via tier recompute")
	}
}

func TestCatalogService_RegisterPermission_leavesTheCacheAloneWhenNoRoleChanges(t *testing.T) {
	// Arrange: a first registration, then the same one again (every deploy
	// registers the whole catalog).
	ctx := context.Background()
	cache := &fakePermissionCache{}
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles(), admin.WithCacheInvalidation(cache))
	if err := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierReader); err != nil {
		t.Fatalf("first registration: %v", err)
	}
	after := cache.invalidateAllCalls

	// Act
	err := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierReader)

	// Assert
	if err != nil {
		t.Fatalf("second registration: %v", err)
	}
	if after == 0 {
		t.Fatal("the first registration did not invalidate")
	}
	if cache.invalidateAllCalls != after {
		t.Fatalf("InvalidateAll calls = %d, want still %d", cache.invalidateAllCalls, after)
	}
}

func TestCatalogService_RegisterPermission_retriesAnInvalidationThatFailed(t *testing.T) {
	// Arrange: the roles are written but the cache cannot be invalidated.
	ctx := context.Background()
	cache := &fakePermissionCache{err: errors.New("valkey down")}
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles(), admin.WithCacheInvalidation(cache))
	if err := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierReader); err == nil {
		t.Fatal("first registration: want the invalidation error")
	}
	cache.err = nil
	before := cache.invalidateAllCalls

	// Act: the seed job runs again; the roles already hold the new bits.
	err := svc.RegisterPermission(ctx, "iam", "user.get", rbac.TierReader)

	// Assert
	if err != nil {
		t.Fatalf("second registration: %v", err)
	}
	if cache.invalidateAllCalls != before+1 {
		t.Fatalf("InvalidateAll calls = %d, want %d", cache.invalidateAllCalls, before+1)
	}
}

// The cached decisions also depend on whether a service is opt-in, which is
// written after the catalog (CF-28).
func TestCatalogService_InvalidateOnEnablementChange_invalidatesOnlyOnAChange(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cache := &fakePermissionCache{}
	svc := admin.NewCatalogService(newFakePermissions(), newFakeRoles(), admin.WithCacheInvalidation(cache))

	// Act and assert: first seen, unchanged, changed, and changed back after
	// the stored row moved without the fingerprint (a failed invalidation).
	for _, step := range []struct {
		previous, enablement string
		want                 int
	}{{"", "OPT_IN", 1}, {"OPT_IN", "OPT_IN", 1}, {"OPT_IN", "ALWAYS_ON", 2}, {"OPT_IN", "ALWAYS_ON", 3}} {
		if err := svc.InvalidateOnEnablementChange(ctx, "database", step.previous, step.enablement); err != nil {
			t.Fatalf("InvalidateOnEnablementChange(%s): %v", step.enablement, err)
		}
		if cache.invalidateAllCalls != step.want {
			t.Fatalf("%s to %s: InvalidateAll calls = %d, want %d", step.previous, step.enablement, cache.invalidateAllCalls, step.want)
		}
	}
}
