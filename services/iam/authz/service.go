// Package authz implements IamAuthzService's authorization-check core
// (design doc 2, 6): CheckPermission, CheckPermissions, and
// ListEffectivePermissions.
//
// This is the L3 (Postgres, source of truth) resolution path (design doc
// 6.3 step 5): it re-derives effective permissions from role_bindings,
// group_members, and roles on every call. L2 (Valkey) and L1 (Node Agent
// in-memory) caching sit in front of this in later phases; Service itself
// never needs to know they exist.
package authz

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/rbac"
)

// defaultCatalogTTL bounds how long loadCatalog serves the permission
// catalog from its in-process cache before paying another Postgres round
// trip (2026-09-26 perf-testing finding: loadCatalog previously queried
// Postgres on every single call, even when the effective-permissions half
// of the request was already served from L2). Matches services/iam/nodeagent's
// L1 cache TTL order of magnitude - permission registration is a rare,
// deploy-time event, so a few seconds of staleness is an acceptable
// trade-off for cutting the per-call round trip.
const defaultCatalogTTL = 5 * time.Second

// roleBindingLister is the subset of *repo.RoleBindingRepository Service
// needs to resolve which role bindings apply within a project.
type roleBindingLister interface {
	ListByProject(ctx context.Context, projectID string) ([]rbac.RoleBinding, error)
}

// groupAncestorResolver is the subset of *repo.GroupRepository Service needs
// to resolve a principal's transitive group memberships.
type groupAncestorResolver interface {
	ResolveAncestorGroupIDs(ctx context.Context, principal rbac.Principal) ([]string, error)
}

// roleGetter is the subset of *repo.RoleRepository Service needs to resolve
// role_ids referenced by RoleBindings into their permission_bitmasks, in a
// single batched round trip rather than one round trip per distinct
// RoleID.
type roleGetter interface {
	GetByIDs(ctx context.Context, ids []string) ([]repo.Role, error)
}

// permissionLister is the subset of *repo.PermissionRepository Service needs
// to build the permission_key <-> bit_index catalog.
type permissionLister interface {
	List(ctx context.Context) ([]rbac.CatalogEntry, error)
}

// effectivePermissionsCache is the L2 (Valkey) cache for a principal's
// effective permission bitmask within a project (design doc 6.1/6.5). It
// sits between L1 (Node Agent, a later phase) and L3 (Postgres, source of
// truth): Service checks it first and, on a miss, recomputes from L3 and
// writes the result back before returning. A nil cache (the default)
// disables L2 entirely, falling straight through to L3 on every call.
//
// A cache read/write failure (e.g. Valkey unreachable) is deliberately not
// fail-closed: L2 is a hot-path optimization in front of L3, not part of the
// authorization decision itself, so Service absorbs cache errors and falls
// back to recomputing from Postgres rather than denying the request.
//
// An entry is an rbac.Effective: the permissions the principal may use plus
// the ones it holds but cannot use because their OPT_IN service is not enabled
// (ADR-0100), so a cached denial still knows its reason.
type effectivePermissionsCache interface {
	Get(ctx context.Context, projectID string, principal rbac.Principal) (rbac.Effective, bool, error)
	Set(ctx context.Context, projectID string, principal rbac.Principal, e rbac.Effective, gen cache.Generation) error
	// Generation is read before L3 is and handed back to Set, so a result
	// computed from data that an invalidation has since overtaken is not
	// served (CF-12).
	Generation(ctx context.Context, projectID string) (cache.Generation, error)
}

// Service implements IamAuthzService's authorization-check RPCs.
type Service struct {
	roleBindings roleBindingLister
	groups       groupAncestorResolver
	roles        roleGetter
	permissions  permissionLister
	cache        effectivePermissionsCache
	// projectStates, when set, masks permissions by Project lifecycle state at
	// L3 (ADR-0090).
	projectStates projectStateGetter
	// enabledServices/optInServices, when set, drop the permissions of OPT_IN
	// services a Project has not enabled, at L3 (ADR-0100). optInMu,
	// optInExpiresAt and optInCached are optInServices' in-process TTL cache
	// (see loadOptInServices).
	enabledServices enabledServicesGetter
	optInServices   optInServiceLister
	optInMu         sync.Mutex
	optInExpiresAt  time.Time
	optInCached     []string
	optInEpoch      int64
	// deactivated, when set, denies deactivated users (ADR-0139).
	revoked     *revokedClients
	deactivated *deactivatedUsers

	// catalogMu/catalogTTL/catalogExpiresAt/catalogCached implement
	// loadCatalog's in-process TTL cache. The mutex is held across the
	// Postgres round trip itself (not just the read), so concurrent callers
	// racing in right after expiry coalesce into a single permissions.List
	// call rather than each issuing their own.
	catalogMu        sync.Mutex
	catalogTTL       time.Duration
	catalogExpiresAt time.Time
	catalogCached    rbac.Catalog
	catalogEpoch     int64
	now              func() time.Time

	// misses coalesces concurrent L3 resolutions (see resolveShared).
	misses singleflight.Group
}

// Option configures optional Service dependencies without changing
// NewService's required-argument signature.
type Option func(*Service)

// WithEffectivePermissionsCache enables L2 (Valkey) caching of effective
// permission bitmasks (design doc 6.1/6.5). A cache that does not answer is
// given up on after l2Timeout (see boundedCache).
func WithEffectivePermissionsCache(cache effectivePermissionsCache) Option {
	return func(s *Service) { s.cache = newBoundedCache(cache, l2Timeout, l2Rest, time.Now) }
}

// WithCatalogTTL overrides defaultCatalogTTL for loadCatalog's in-process
// cache.
func WithCatalogTTL(ttl time.Duration) Option {
	return func(s *Service) { s.catalogTTL = ttl }
}

// WithClock overrides loadCatalog's clock (time.Now by default), so tests
// can control TTL expiry deterministically.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

func NewService(
	roleBindings roleBindingLister,
	groups groupAncestorResolver,
	roles roleGetter,
	permissions permissionLister,
	opts ...Option,
) *Service {
	s := &Service{
		roleBindings: roleBindings,
		groups:       groups,
		roles:        roles,
		permissions:  permissions,
		catalogTTL:   defaultCatalogTTL,
		now:          time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CheckPermission reports whether principal holds permissionKey within
// projectID. Per design doc 6.6, any error must be treated by the caller as
// a deny (fail-closed) - this includes an unrecognized permission_key, which
// this method surfaces as an error rather than silently returning false.
func (s *Service) CheckPermission(ctx context.Context, projectID string, principal rbac.Principal, permissionKey string) (bool, error) {
	decision, err := s.CheckPermissionDecision(ctx, projectID, principal, permissionKey)
	return decision.Allowed, err
}

// CheckPermissionDecision is CheckPermission that also says why a denial
// happened (ADR-0100): DenyReasonServiceNotEnabled only when the principal
// holds the permission but its OPT_IN service is not enabled on the project,
// otherwise DenyReasonPermissionDenied - so a principal without the permission
// learns nothing about which services the project has enabled.
func (s *Service) CheckPermissionDecision(ctx context.Context, projectID string, principal rbac.Principal, permissionKey string) (Decision, error) {
	start := time.Now()
	effective, catalog, tier, err := s.resolveEffective(ctx, projectID, principal)
	if err != nil {
		return Decision{}, err
	}
	allowed, err := catalog.Allows(effective.Granted, permissionKey)
	if err != nil {
		return Decision{}, fmt.Errorf("authz: check permission: %w", err)
	}
	observability.RecordAuthzCheckDuration(ctx, tier, allowed, time.Since(start))
	if allowed {
		return Decision{Allowed: true}, nil
	}
	serviceDisabled, err := catalog.Allows(effective.ServiceDisabled, permissionKey)
	if err != nil {
		return Decision{}, fmt.Errorf("authz: check permission: %w", err)
	}
	if serviceDisabled {
		serviceID, _ := catalog.ServiceOf(permissionKey)
		return Decision{Reason: DenyReasonServiceNotEnabled, ServiceID: serviceID}, nil
	}
	return Decision{Reason: DenyReasonPermissionDenied}, nil
}

// CheckPermissions batches CheckPermission for multiple permission_keys
// against the same project_id/principal. If any permission_key is
// unrecognized, the whole call fails (fail-closed) rather than returning a
// partial map, since that signals a caller bug rather than "not granted".
func (s *Service) CheckPermissions(ctx context.Context, projectID string, principal rbac.Principal, permissionKeys []string) (map[string]bool, error) {
	start := time.Now()
	effective, catalog, tier, err := s.resolveEffective(ctx, projectID, principal)
	if err != nil {
		return nil, err
	}

	result := make(map[string]bool, len(permissionKeys))
	for _, key := range permissionKeys {
		allowed, err := catalog.Allows(effective.Granted, key)
		if err != nil {
			return nil, fmt.Errorf("authz: check permissions: %w", err)
		}
		result[key] = allowed
	}
	duration := time.Since(start)
	for _, allowed := range result {
		observability.RecordAuthzCheckDuration(ctx, tier, allowed, duration)
	}
	return result, nil
}

// CheckPermissionForPrincipals is CheckPermissions' counterpart on the
// opposite axis: one permission_key checked against many principals within
// the same project_id, rather than many permission_keys against one
// principal. It exists to collapse notification-worker's PROJECT-scope
// fan-out N+1 (one CheckPermission RPC per RoleBinding candidate - see
// the loadtest-notification-worker-publishevents record (git history)'s
// "PROJECT-scope Fan-out Measurement" section) into a single RPC.
//
// Unlike CheckPermission/CheckPermissions, the project's RoleBindings and
// their roles' bitmasks are fetched once and reused across every principal
// (they do not vary per principal), rather than once per principal as a
// naive per-principal loop over resolveEffective would do - only ancestor
// group resolution and the L2 cache lookup remain inherently per principal.
// The returned map is keyed by principal_id; if any permission_key is
// unrecognized or any principal's resolution fails, the whole call fails
// (fail-closed), matching CheckPermissions.
func (s *Service) CheckPermissionForPrincipals(ctx context.Context, projectID string, principals []rbac.Principal, permissionKey string) (map[string]bool, error) {
	result := make(map[string]bool, len(principals))
	if len(principals) == 0 {
		return result, nil
	}

	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return nil, err
	}

	// The snapshot is taken at the first cache miss and shared by every later
	// one, so all of them are written back under the generation read before
	// the bindings were (CF-12).
	var snapshot *projectSnapshot
	loadSnapshot := func() (*projectSnapshot, error) {
		if snapshot == nil {
			loaded, err := s.loadProjectSnapshot(ctx, projectID, catalog)
			if err != nil {
				return nil, err
			}
			snapshot = loaded
		}
		return snapshot, nil
	}

	for _, principal := range principals {
		start := time.Now()
		effective, tier, err := s.resolveEffectiveCached(ctx, projectID, principal, loadSnapshot)
		if err != nil {
			return nil, err
		}

		allowed, err := catalog.Allows(effective.Granted, permissionKey)
		if err != nil {
			return nil, fmt.Errorf("authz: check permission for principals: %w", err)
		}
		observability.RecordAuthzCheckDuration(ctx, tier, allowed, time.Since(start))
		result[principal.ID] = allowed
	}

	return result, nil
}

// projectSnapshot is what every L3 miss of one batch is computed from: the
// parts of a resolution that do not vary per principal, and the generation
// they were read under.
type projectSnapshot struct {
	gen cache.Generation
	// genErr is non-nil when the generation is unknown: nothing computed from
	// this snapshot may be cached then.
	genErr       error
	catalog      rbac.Catalog
	bindings     []rbac.RoleBinding
	roleBitmasks map[string]rbac.PermissionSet
}

// loadProjectSnapshot reads the generation first and everything else after it,
// so a change made in between leaves the results under an outdated generation.
func (s *Service) loadProjectSnapshot(ctx context.Context, projectID string, catalog rbac.Catalog) (*projectSnapshot, error) {
	snapshot := &projectSnapshot{catalog: catalog}
	snapshot.gen, snapshot.genErr = s.cacheGeneration(ctx, projectID)
	var err error
	if snapshot.genErr == nil {
		ctx = withEpoch(ctx, snapshot.gen)
		if snapshot.catalog, err = s.loadCatalog(ctx); err != nil {
			return nil, err
		}
	}
	snapshot.bindings, snapshot.roleBitmasks, err = s.loadProjectBindingsAndRoles(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}

// resolveEffectiveCached resolves principal's effective PermissionSet within
// projectID, consulting the L2 cache first (like resolveEffective) and
// falling through to L3 on a miss. loadSnapshot reads the project once for a
// whole batch (see CheckPermissionForPrincipals), however many principals miss
// the cache.
func (s *Service) resolveEffectiveCached(
	ctx context.Context,
	projectID string,
	principal rbac.Principal,
	loadSnapshot func() (*projectSnapshot, error),
) (rbac.Effective, string, error) {
	denied, err := s.isDeactivated(ctx, principal)
	if err != nil {
		return rbac.Effective{}, "", err
	}
	if denied {
		return rbac.Effective{Granted: rbac.NewPermissionSet(), ServiceDisabled: rbac.NewPermissionSet()}, observability.TierL3, nil
	}
	if s.cache != nil {
		if cached, ok, err := s.cache.Get(ctx, projectID, principal); err == nil && ok {
			return cached, observability.TierL2, nil
		}
	}
	snapshot, err := loadSnapshot()
	if err != nil {
		return rbac.Effective{}, "", err
	}
	if snapshot.genErr == nil {
		ctx = withEpoch(ctx, snapshot.gen)
	}

	ancestorGroupIDs, err := s.groups.ResolveAncestorGroupIDs(ctx, principal)
	if err != nil {
		return rbac.Effective{}, "", fmt.Errorf("authz: resolve ancestor groups: %w", err)
	}

	held := rbac.EffectivePermissions(snapshot.bindings, snapshot.roleBitmasks, projectID, principal, ancestorGroupIDs)
	held, err = s.applyProjectState(ctx, projectID, held)
	if err != nil {
		return rbac.Effective{}, "", err
	}
	effective, err := s.applyServiceEnablement(ctx, projectID, snapshot.catalog, held)
	if err != nil {
		return rbac.Effective{}, "", err
	}

	if snapshot.genErr == nil {
		s.cacheSet(ctx, projectID, principal, effective, snapshot.gen)
	}

	return effective, observability.TierL3, nil
}

// cacheGeneration reads the project's L2 epoch before L3 is read. With no L2
// it returns the zero epoch and no error; when L2 cannot answer it returns the
// error, and the caller then skips the write-back (a result with no known
// epoch must not be cached).
func (s *Service) cacheGeneration(ctx context.Context, projectID string) (cache.Generation, error) {
	if s.cache == nil {
		return cache.Generation{}, errNoL2
	}
	return s.cache.Generation(ctx, projectID)
}

var errNoL2 = errors.New("authz: no L2 cache configured")

// cacheSet writes a recomputed entry back to L2. A failure is absorbed: L2 is
// an optimization in front of L3, not part of the decision.
func (s *Service) cacheSet(ctx context.Context, projectID string, principal rbac.Principal, e rbac.Effective, gen cache.Generation) {
	_ = s.cache.Set(ctx, projectID, principal, e, gen)
}

// loadProjectBindingsAndRoles lists projectID's RoleBindings and resolves
// every distinct RoleID they reference into its PermissionSet, in one
// roles.GetByIDs call - the shared, principal-independent half of
// resolveEffectiveFromPostgres, factored out so CheckPermissionForPrincipals
// can reuse it across many principals instead of repeating it per principal.
func (s *Service) loadProjectBindingsAndRoles(ctx context.Context, projectID string) ([]rbac.RoleBinding, map[string]rbac.PermissionSet, error) {
	bindings, err := s.roleBindings.ListByProject(ctx, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("authz: list role bindings: %w", err)
	}

	roleIDs := make([]string, 0, len(bindings))
	seen := make(map[string]bool, len(bindings))
	for _, b := range bindings {
		if seen[b.RoleID] {
			continue
		}
		seen[b.RoleID] = true
		roleIDs = append(roleIDs, b.RoleID)
	}

	roleBitmasks := make(map[string]rbac.PermissionSet, len(roleIDs))
	if len(roleIDs) > 0 {
		roles, err := s.roles.GetByIDs(ctx, roleIDs)
		if err != nil {
			return nil, nil, fmt.Errorf("authz: get roles: %w", err)
		}
		for _, role := range roles {
			roleBitmasks[role.ID] = role.Permissions
		}
		for _, id := range roleIDs {
			if _, ok := roleBitmasks[id]; !ok {
				return nil, nil, fmt.Errorf("authz: get role %s: %w", id, repo.ErrNotFound)
			}
		}
	}

	return bindings, roleBitmasks, nil
}

// ListEffectivePermissions returns every permission_key principal holds
// within projectID (used by management UIs; design doc 8): those it can use,
// and apart from them those of services the Project has not enabled.
func (s *Service) ListEffectivePermissions(ctx context.Context, projectID string, principal rbac.Principal) (granted, serviceDisabled []string, err error) {
	effective, catalog, _, err := s.resolveEffective(ctx, projectID, principal)
	if err != nil {
		return nil, nil, err
	}
	return catalog.Keys(effective.Granted), catalog.Keys(effective.ServiceDisabled), nil
}

// resolveEffective loads everything needed to answer an authorization
// question for principal within projectID: the union of PermissionSets
// granted by every RoleBinding that targets principal directly or one of
// its ancestor groups, plus the permission_key <-> bit_index catalog to
// interpret it. It consults the L2 cache first (design doc 6.3 step 4) and
// falls through to L3 (Postgres) on a miss or a cache error, writing the
// recomputed result back to L2 before returning (design doc 6.3 step 5).
// The returned tier (observability.TierL2/TierL3, design doc 8章) tells the
// caller which one actually answered, for minerva.authz.check.duration.
func (s *Service) resolveEffective(ctx context.Context, projectID string, principal rbac.Principal) (rbac.Effective, rbac.Catalog, string, error) {
	denied, err := s.isDeactivated(ctx, principal)
	if err != nil {
		return rbac.Effective{}, rbac.Catalog{}, "", err
	}
	if denied {
		catalog, err := s.loadCatalog(ctx)
		if err != nil {
			return rbac.Effective{}, rbac.Catalog{}, "", err
		}
		return rbac.Effective{Granted: rbac.NewPermissionSet(), ServiceDisabled: rbac.NewPermissionSet()}, catalog, observability.TierL3, nil
	}
	if s.cache != nil {
		if cached, ok, err := s.cache.Get(ctx, projectID, principal); err == nil && ok {
			catalog, err := s.loadCatalog(ctx)
			if err != nil {
				return rbac.Effective{}, rbac.Catalog{}, "", err
			}
			return cached, catalog, observability.TierL2, nil
		}
	}

	gen, genErr := s.cacheGeneration(ctx, projectID)
	if genErr != nil {
		// No epoch: nothing tells a result read before an invalidation from
		// one read after it, so the call reads L3 itself and writes nothing.
		r, err := s.resolveFromL3(ctx, projectID, principal)
		if err != nil {
			return rbac.Effective{}, rbac.Catalog{}, "", err
		}
		return r.effective, r.catalog, observability.TierL3, nil
	}

	r, err := s.resolveShared(ctx, projectID, principal, gen)
	if err != nil {
		return rbac.Effective{}, rbac.Catalog{}, "", err
	}
	return r.effective, r.catalog, observability.TierL3, nil
}

// resolution is what one L3 resolution yields.
type resolution struct {
	effective rbac.Effective
	catalog   rbac.Catalog
}

// sharedResolveTimeout bounds an L3 resolution several callers wait for, which
// no single caller's context may cancel.
const sharedResolveTimeout = 10 * time.Second

// resolveShared makes concurrent misses for the same principal, project and L2
// epoch share one L3 resolution and its write-back (CF-28). The epoch is part
// of the key so that a call arriving after an invalidation never receives what
// was read before it. Each caller stops waiting when its own context ends.
func (s *Service) resolveShared(ctx context.Context, projectID string, principal rbac.Principal, gen cache.Generation) (resolution, error) {
	key := fmt.Sprintf("%s|%d|%s|%v", projectID, principal.Type, principal.ID, gen)
	ch := s.misses.DoChan(key, func() (any, error) {
		shared, cancel := context.WithTimeout(withEpoch(context.WithoutCancel(ctx), gen), sharedResolveTimeout)
		defer cancel()
		r, err := s.resolveFromL3(shared, projectID, principal)
		if err != nil {
			return nil, err
		}
		s.cacheSet(shared, projectID, principal, r.effective, gen)
		return r, nil
	})
	select {
	case <-ctx.Done():
		return resolution{}, fmt.Errorf("authz: resolve permissions: %w", ctx.Err())
	case res := <-ch:
		if res.Err != nil {
			return resolution{}, res.Err
		}
		return res.Val.(resolution), nil
	}
}

// resolveFromL3 derives principal's effective permissions in projectID from
// Postgres.
func (s *Service) resolveFromL3(ctx context.Context, projectID string, principal rbac.Principal) (resolution, error) {
	held, err := s.resolveEffectiveFromPostgres(ctx, projectID, principal)
	if err != nil {
		return resolution{}, err
	}
	held, err = s.applyProjectState(ctx, projectID, held)
	if err != nil {
		return resolution{}, err
	}

	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return resolution{}, err
	}
	effective, err := s.applyServiceEnablement(ctx, projectID, catalog, held)
	if err != nil {
		return resolution{}, err
	}

	return resolution{effective: effective, catalog: catalog}, nil
}

// resolveEffectiveFromPostgres is the L3 (source of truth) resolution path:
// it re-derives effective permissions from role_bindings, group_members, and
// roles, bypassing the L2 cache entirely. The project-wide (principal-
// independent) half of this - listing RoleBindings and resolving their
// roles' bitmasks - is shared with CheckPermissionForPrincipals via
// loadProjectBindingsAndRoles, so that logic has a single source of truth.
func (s *Service) resolveEffectiveFromPostgres(ctx context.Context, projectID string, principal rbac.Principal) (rbac.PermissionSet, error) {
	ancestorGroupIDs, err := s.groups.ResolveAncestorGroupIDs(ctx, principal)
	if err != nil {
		return rbac.PermissionSet{}, fmt.Errorf("authz: resolve ancestor groups: %w", err)
	}

	bindings, roleBitmasks, err := s.loadProjectBindingsAndRoles(ctx, projectID)
	if err != nil {
		return rbac.PermissionSet{}, err
	}

	return rbac.EffectivePermissions(bindings, roleBitmasks, projectID, principal, ancestorGroupIDs), nil
}

// epochKey carries the L2 InvalidateAll epoch a resolution is made under.
type epochKey struct{}

// withEpoch makes loadCatalog and loadOptInServices reload an in-process copy
// taken before the epoch of gen, so that nothing older than an InvalidateAll is
// cached under the epoch that follows it (CF-28).
func withEpoch(ctx context.Context, gen cache.Generation) context.Context {
	return context.WithValue(ctx, epochKey{}, gen.Global())
}

func epochOf(ctx context.Context) int64 {
	epoch, _ := ctx.Value(epochKey{}).(int64)
	return epoch
}

// loadCatalog builds the permission_key <-> bit_index catalog, independent
// of whether the effective-permissions bitmask itself came from L2 or L3 -
// the catalog is not part of the cached effective-permissions entry. It is
// served from an in-process cache for up to catalogTTL before reloading
// from L3 (see the Service.catalogMu field group's doc comment); a failed
// reload never updates catalogExpiresAt, so it is retried on the very next
// call rather than being treated as a validly cached result.
func (s *Service) loadCatalog(ctx context.Context) (rbac.Catalog, error) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()

	epoch := epochOf(ctx)
	if !s.catalogExpiresAt.IsZero() && s.now().Before(s.catalogExpiresAt) && epoch <= s.catalogEpoch {
		return s.catalogCached, nil
	}

	entries, err := s.permissions.List(ctx)
	if err != nil {
		return rbac.Catalog{}, fmt.Errorf("authz: list permission catalog: %w", err)
	}
	catalog, err := rbac.NewCatalog(entries)
	if err != nil {
		return rbac.Catalog{}, fmt.Errorf("authz: build permission catalog: %w", err)
	}

	s.catalogCached = catalog
	s.catalogEpoch = max(epoch, s.catalogEpoch)
	s.catalogExpiresAt = s.now().Add(s.catalogTTL)
	return catalog, nil
}
