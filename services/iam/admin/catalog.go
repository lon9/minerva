// Package admin implements IAM Admin's business logic: the low-frequency,
// write-heavy CRUD and catalog-management side of IAM (design doc 2), as
// opposed to the read-only, high-frequency IamAuthzService.
package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// ErrRoleTypeConflict is returned when a basic/predefined role name is
// re-registered under a different role type than it already has. Names are
// globally unique across basic+predefined roles (idx_roles_global_name,
// design doc 5), so this can only happen if a name is reused across kinds.
var ErrRoleTypeConflict = errors.New("admin: role name already registered as a different role type")

// BasicRoleNames are the three fixed basic role names (design doc 4,
// ADR-0052). The rows themselves are seeded by migration
// (db/migrations/000015_seed_basic_roles.up.sql), not by this package.
var BasicRoleNames = []string{"strategos", "tactician", "scout"}

// basicRoleTiers maps each basic role name to the maximum rbac.Tier
// (ADR-0029) its permission set should include: scout gets reader-tier
// keys only, tactician gets reader+writer, strategos gets all three. This
// is the derivation recomputeBasicRolePermissions uses instead of an
// explicit, overwrite-prone permission_key list per role.
var basicRoleTiers = map[string]rbac.Tier{
	"strategos": rbac.TierAdmin,
	"tactician": rbac.TierWriter,
	"scout":     rbac.TierReader,
}

// permissionCatalog is the subset of *repo.PermissionRepository
// CatalogService needs: registering/updating a permission and resolving the
// current permission_key/bit_index/tier catalog.
type permissionCatalog interface {
	GetBitIndex(ctx context.Context, service, permissionKey string) (bitIndex int, ok bool, err error)
	NextBitIndex(ctx context.Context) (int, error)
	Create(ctx context.Context, service, permissionKey string, bitIndex int, tier rbac.Tier) (string, error)
	UpdateTier(ctx context.Context, service, permissionKey string, tier rbac.Tier) error
	List(ctx context.Context) ([]rbac.CatalogEntry, error)
}

// permissionCatalogReader is the read-only slice of permissionCatalog
// resolvePermissionSet needs. Any permissionCatalog also satisfies it.
type permissionCatalogReader interface {
	List(ctx context.Context) ([]rbac.CatalogEntry, error)
}

// resolvePermissionSet converts permissionKeys into a PermissionSet by
// loading the current permission_key/bit_index catalog and translating
// through it (design doc 9: permission_key is the only representation
// exposed outside pkg/rbac). Used by RegisterPredefinedRole/CustomRoleService
// (Create/Update), which still take an explicit permission_key list rather
// than being tier-derived - only basic roles are tier-derived (ADR-0029).
func resolvePermissionSet(ctx context.Context, permissions permissionCatalogReader, permissionKeys []string) (rbac.PermissionSet, error) {
	entries, err := permissions.List(ctx)
	if err != nil {
		return rbac.PermissionSet{}, err
	}
	catalog, err := rbac.NewCatalog(entries)
	if err != nil {
		return rbac.PermissionSet{}, err
	}
	return catalog.ToPermissionSet(permissionKeys)
}

// roleCatalog is the subset of *repo.RoleRepository CatalogService needs:
// looking up a basic/predefined role by name, creating a predefined role,
// and overwriting a role's permission set (used both by
// RegisterPredefinedRole and recomputeBasicRolePermissions below).
type roleCatalog interface {
	GetByName(ctx context.Context, name string) (repo.Role, error)
	Create(ctx context.Context, role repo.Role) (string, error)
	UpdatePermissions(ctx context.Context, id string, permissions rbac.PermissionSet) error
}

// permissionCache is the subset of *cache.EffectivePermissionsCache
// CatalogService needs: recomputeBasicRolePermissions invalidates every
// cached effective-permissions entry after changing a basic role's
// permission set (ADR-0029/ADR-0032). Unlike a RoleBinding/group_members
// change (services/iam/admin/rolebinding.go, group_membership.go), which
// affects one project and so calls InvalidateProject, a basic role's
// permission_bitmask is shared by every RoleBinding pointing at it across
// every project, so nothing narrower than the whole cache can express the
// change.
type permissionCache interface {
	InvalidateAll(ctx context.Context) error
	// RoleFingerprint returns what SetRoleFingerprint last stored for roleID,
	// or "" when nothing is stored.
	RoleFingerprint(ctx context.Context, roleID string) (string, error)
	SetRoleFingerprint(ctx context.Context, roleID, fingerprint string) error
}

// noopPermissionCache is CatalogService's default permissionCache:
// RegisterPermission must keep working for callers that don't wire one in
// (e.g. tests, or -seed-iam-permissions run before Valkey is reachable).
type noopPermissionCache struct{}

func (noopPermissionCache) InvalidateAll(context.Context) error { return nil }

func (noopPermissionCache) RoleFingerprint(context.Context, string) (string, error) { return "", nil }

func (noopPermissionCache) SetRoleFingerprint(context.Context, string, string) error { return nil }

// CatalogService implements IAM Admin's permission-catalog registration
// (iam_admin.proto, design doc 9): RegisterPermission (tier-based,
// ADR-0029) and RegisterPredefinedRole (explicit permission_key list,
// unchanged - predefined roles are curated per-service bundles, not
// tier-derived).
type CatalogService struct {
	permissions permissionCatalog
	roles       roleCatalog
	cache       permissionCache
}

// CatalogServiceOption configures optional CatalogService collaborators.
type CatalogServiceOption func(*CatalogService)

// WithCacheInvalidation makes RegisterPermission invalidate the L2
// effective-permissions cache whenever it changes a basic role's permission
// set. Without it, or with a nil cache, a principal whose effective
// permissions were already cached before a new permission_key was
// registered stays denied for that key until an unrelated
// RoleBinding/group_members change happens to invalidate the entry -
// ADR-0032's push-based, non-TTL'd cache has no other way to notice.
func WithCacheInvalidation(cache permissionCache) CatalogServiceOption {
	return func(s *CatalogService) {
		if cache != nil {
			s.cache = cache
		}
	}
}

func NewCatalogService(permissions permissionCatalog, roles roleCatalog, opts ...CatalogServiceOption) *CatalogService {
	s := &CatalogService{permissions: permissions, roles: roles, cache: noopPermissionCache{}}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// RegisterPermission idempotently registers permissionKey under service at
// the given tier, auto-assigning the next bit_index if it isn't already
// registered (bit_index is never reassigned once allocated, design doc 9 -
// re-registering an existing key only updates its tier). The caller never
// receives the bit_index (internal representation stays inside IAM).
// Concurrent callers are not made safe here by design - registration is
// expected to run from a single deploy-time seed job, not concurrently from
// multiple service replicas (design doc 9).
//
// Every call recomputes the three basic roles' permission sets from the
// full catalog (ADR-0029) so that registering permissions in any order,
// from any number of independent services' seed jobs, converges on the
// same result - unlike the old RegisterBasicRole(name, explicit keys)
// design, which overwrote a role's whole permission set and so silently
// discarded whichever service registered last.
func (s *CatalogService) RegisterPermission(ctx context.Context, service, permissionKey string, tier rbac.Tier) error {
	if service == "" || permissionKey == "" {
		return fmt.Errorf("admin: service and permission_key are required")
	}

	if _, ok, err := s.permissions.GetBitIndex(ctx, service, permissionKey); err != nil {
		return err
	} else if ok {
		if err := s.permissions.UpdateTier(ctx, service, permissionKey, tier); err != nil {
			return fmt.Errorf("admin: register permission %s/%s: update tier: %w", service, permissionKey, err)
		}
	} else {
		next, err := s.permissions.NextBitIndex(ctx)
		if err != nil {
			return err
		}
		if _, err := s.permissions.Create(ctx, service, permissionKey, next, tier); err != nil {
			return fmt.Errorf("admin: register permission %s/%s: %w", service, permissionKey, err)
		}
	}

	return s.recomputeBasicRolePermissions(ctx)
}

// recomputeBasicRolePermissions rebuilds the scout/tactician/strategos basic
// roles' permission sets from the full permission catalog, grouped by tier
// (ADR-0029). It is order-independent and idempotent: calling it any number
// of times, in any order relative to RegisterPermission calls from any
// number of services, always converges on the same three permission sets.
func (s *CatalogService) recomputeBasicRolePermissions(ctx context.Context) error {
	entries, err := s.permissions.List(ctx)
	if err != nil {
		return fmt.Errorf("admin: recompute basic role permissions: list catalog: %w", err)
	}
	catalog, err := rbac.NewCatalog(entries)
	if err != nil {
		return fmt.Errorf("admin: recompute basic role permissions: build catalog: %w", err)
	}

	var writes []roleWrite
	for _, name := range BasicRoleNames {
		role, err := s.roles.GetByName(ctx, name)
		if err != nil {
			return fmt.Errorf("admin: recompute basic role permissions: get %q (has migration 000015 run?): %w", name, err)
		}
		writes = append(writes, roleWrite{role: role, permissions: catalog.PermissionSetForTier(basicRoleTiers[name])})
	}
	if err := s.applyRolePermissions(ctx, writes); err != nil {
		return fmt.Errorf("admin: recompute basic role permissions: %w", err)
	}
	return nil
}

// roleWrite is a shared role and the permissions it must end up with.
type roleWrite struct {
	role        repo.Role
	permissions rbac.PermissionSet
}

// applyRolePermissions writes the roles that differ and drops the whole L2
// cache only when one did, or when an earlier run wrote a role and failed
// before invalidating: every deploy registers the whole catalog again, and
// invalidating each time would send every authorization check to Postgres
// (CF-28). The fingerprint is stored after the invalidation succeeded, which
// is what makes that second case visible.
func (s *CatalogService) applyRolePermissions(ctx context.Context, writes []roleWrite) error {
	stale := false
	for _, w := range writes {
		want := fingerprint(w.permissions)
		if fingerprint(w.role.Permissions) != want {
			if err := s.roles.UpdatePermissions(ctx, w.role.ID, w.permissions); err != nil {
				return fmt.Errorf("update %q: %w", w.role.Name, err)
			}
			stale = true
			continue
		}
		// An unreadable fingerprint counts as stale.
		if applied, err := s.cache.RoleFingerprint(ctx, w.role.ID); err != nil || applied != want {
			stale = true
		}
	}
	if !stale {
		return nil
	}
	if err := s.cache.InvalidateAll(ctx); err != nil {
		return fmt.Errorf("invalidate cache: %w", err)
	}
	for _, w := range writes {
		if err := s.cache.SetRoleFingerprint(ctx, w.role.ID, fingerprint(w.permissions)); err != nil {
			return fmt.Errorf("record %q as invalidated: %w", w.role.Name, err)
		}
	}
	return nil
}

// fingerprint identifies a permission set; trailing zero bytes do not change it.
func fingerprint(p rbac.PermissionSet) string {
	sum := sha256.Sum256(bytes.TrimRight(p.Bytes(), "\x00"))
	return hex.EncodeToString(sum[:])
}

// InvalidateOnEnablementChange drops the L2 cache when a service's opt-in
// class differs from the one stored before (previous), or from the one the
// cache was last invalidated for: the first covers a change back after a failed
// invalidation, the second a run that stopped in between. Cached
// decisions include it (authz.applyServiceEnablement), and it is written after
// the catalog, so RegisterCatalog's invalidation does not cover it.
func (s *CatalogService) InvalidateOnEnablementChange(ctx context.Context, serviceName, previous, enablement string) error {
	key := "enablement-" + serviceName
	want := "enablement=" + enablement
	// An unreadable fingerprint counts as changed.
	if applied, err := s.cache.RoleFingerprint(ctx, key); err == nil && applied == want && previous == enablement {
		return nil
	}
	if err := s.cache.InvalidateAll(ctx); err != nil {
		return fmt.Errorf("admin: invalidate cache for %s enablement: %w", serviceName, err)
	}
	if err := s.cache.SetRoleFingerprint(ctx, key, want); err != nil {
		return fmt.Errorf("admin: record %s enablement as invalidated: %w", serviceName, err)
	}
	return nil
}

// GetRoleByName resolves a basic/predefined role by name - used by
// SeedIAMPermissions/InitializeServiceCatalog to return the resulting
// "strategos" role, and by anything else that needs a role_id from a role name
// without going through IamAdminService's CheckPermission-gated GetRole.
func (s *CatalogService) GetRoleByName(ctx context.Context, name string) (repo.Role, error) {
	return s.roles.GetByName(ctx, name)
}

// RegisterCatalog registers every PermissionSpec and PredefinedRoleSpec a
// service declares (ADR-0029's ServiceOperatorService.DescribeCatalog
// shape), in one call: this is what both SeedIAMPermissions (IAM's own,
// in-process specs) and InitializeServiceCatalog (another service's specs,
// fetched over the network) reduce to.
func (s *CatalogService) RegisterCatalog(ctx context.Context, service string, specs []rbac.PermissionSpec, predefinedRoles []rbac.PredefinedRoleSpec) error {
	for _, spec := range specs {
		if err := s.RegisterPermission(ctx, service, spec.Key, spec.Tier); err != nil {
			return fmt.Errorf("admin: register catalog for %s: %w", service, err)
		}
	}
	for _, role := range predefinedRoles {
		if _, err := s.RegisterPredefinedRole(ctx, role.Name, role.PermissionKeys); err != nil {
			return fmt.Errorf("admin: register catalog for %s: %w", service, err)
		}
	}
	return nil
}

// RegisterPredefinedRole idempotently registers a predefined role: if name
// is new, it is created; if it already exists as a predefined role, its
// permission_bitmask is overwritten to match permissionKeys ("同名なら冪等に
// 上書きする", iam_admin.proto). Unlike basic roles, predefined roles are
// each service's own curated bundle and stay outside the tier system
// (ADR-0029).
func (s *CatalogService) RegisterPredefinedRole(ctx context.Context, name string, permissionKeys []string) (repo.Role, error) {
	permissions, err := resolvePermissionSet(ctx, s.permissions, permissionKeys)
	if err != nil {
		return repo.Role{}, fmt.Errorf("admin: register role %q: %w", name, err)
	}

	existing, err := s.roles.GetByName(ctx, name)
	if errors.Is(err, repo.ErrNotFound) {
		id, err := s.roles.Create(ctx, repo.Role{Type: "predefined", Name: name, Permissions: permissions})
		if err != nil {
			return repo.Role{}, fmt.Errorf("admin: register role %q: %w", name, err)
		}
		return repo.Role{ID: id, Type: "predefined", Name: name, Permissions: permissions}, nil
	}
	if err != nil {
		return repo.Role{}, err
	}
	if existing.Type != "predefined" {
		return repo.Role{}, fmt.Errorf("%w: %q already exists as %q, cannot register as %q", ErrRoleTypeConflict, name, existing.Type, "predefined")
	}

	// A predefined role's permission_bitmask, like a basic role's, is shared
	// by every RoleBinding pointing at it across every project - see
	// permissionCache's doc comment - so a change needs the whole-cache
	// invalidation (a brand new role_id above has nothing cached yet).
	if err := s.applyRolePermissions(ctx, []roleWrite{{role: existing, permissions: permissions}}); err != nil {
		return repo.Role{}, fmt.Errorf("admin: register role %q: %w", name, err)
	}
	existing.Permissions = permissions
	return existing, nil
}
