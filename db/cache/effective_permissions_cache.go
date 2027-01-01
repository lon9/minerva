// Package cache implements IAM's L2 (Valkey) effective-permissions cache
// (design doc 6.1/6.3/6.5, ADR-0032): IAM Authz checks it before falling
// back to db/repo's Postgres-backed L3 source of truth, and IAM Admin
// bulk-deletes from it when RoleBinding/group_members change.
package cache

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/valkeykey"
)

// EffectivePermissionsCache reads and writes L2 cache entries for a
// principal's effective permission bitmask within a project, keyed
// `iam:effective_perms:{project_id}:{principal_type}:{principal_id}` (design doc
// 6.1). RoleBinding/group_members changes invalidate entries by explicit
// delete (design doc 6.5); the TTL is only a safety net that bounds how long
// a stale entry survives when that invalidation fails after the write
// committed.
type EffectivePermissionsCache struct {
	client valkeycompat.Cmdable
	ttl    time.Duration

	invalidateAttempts int
	invalidateBackoff  time.Duration
}

// Defaults for retrying a failed invalidation. The RoleBinding write has
// already committed when InvalidateProject runs, so a brief Valkey blip
// (restart, failover) should not leave stale permissions until the TTL.
// Provisional values: total wait is backoff*(1+2+4) = 350ms with these.
const (
	DefaultInvalidateAttempts = 4
	DefaultInvalidateBackoff  = 50 * time.Millisecond
)

// WithInvalidateRetry sets how many times InvalidateProject tries before it
// gives up and how long it waits after the first failure (doubling each
// time). attempts < 1 or a non-positive backoff is ignored. The wait stops
// as soon as the context is done.
func WithInvalidateRetry(attempts int, backoff time.Duration) EffectivePermissionsOption {
	return func(c *EffectivePermissionsCache) {
		if attempts >= 1 && backoff > 0 {
			c.invalidateAttempts = attempts
			c.invalidateBackoff = backoff
		}
	}
}

// DefaultEffectivePermissionsTTL bounds a stale entry's lifetime when an
// invalidation was missed. It is a provisional value until measured: shorter
// is safer, longer means fewer L3 reads.
const DefaultEffectivePermissionsTTL = time.Hour

// EffectivePermissionsOption configures an EffectivePermissionsCache.
type EffectivePermissionsOption func(*EffectivePermissionsCache)

// WithEffectivePermissionsTTL overrides DefaultEffectivePermissionsTTL.
// A non-positive ttl is ignored: entries must always expire.
func WithEffectivePermissionsTTL(ttl time.Duration) EffectivePermissionsOption {
	return func(c *EffectivePermissionsCache) {
		if ttl > 0 {
			c.ttl = ttl
		}
	}
}

// NewEffectivePermissionsCache wraps client (typically the result of
// valkeycompat.NewAdapter) as an L2 effective-permissions cache.
func NewEffectivePermissionsCache(client valkeycompat.Cmdable, opts ...EffectivePermissionsOption) *EffectivePermissionsCache {
	c := &EffectivePermissionsCache{
		client:             client,
		ttl:                DefaultEffectivePermissionsTTL,
		invalidateAttempts: DefaultInvalidateAttempts,
		invalidateBackoff:  DefaultInvalidateBackoff,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Get returns the cached bitmask for principal within projectID. The second
// return value is false on a cache miss, which is not an error - it simply
// means the caller should fall through to L3.
//
// An entry is only a hit while the project's generation still equals the one
// it was computed under (see Generation), so an entry that a concurrent
// invalidation raced past reads as a miss instead of serving stale permissions.
func (c *EffectivePermissionsCache) Get(ctx context.Context, projectID string, principal rbac.Principal) (rbac.Effective, bool, error) {
	pipe := c.client.Pipeline()
	entry := pipe.Get(ctx, effectivePermissionsKey(projectID, principal))
	projGen := pipe.Get(ctx, projectGenerationKey(projectID))
	allGen := pipe.Get(ctx, globalGenerationKey)
	// Exec reports the first failed command; a missing key (Nil) is expected
	// for all three, so each command's own result is inspected instead.
	_, _ = pipe.Exec(ctx)

	b, err := entry.Bytes()
	if errors.Is(err, valkeycompat.Nil) {
		return rbac.Effective{}, false, nil
	}
	if err != nil {
		return rbac.Effective{}, false, fmt.Errorf("cache: get effective permissions: %w", err)
	}
	current, err := generationFrom(projGen, allGen)
	if err != nil {
		return rbac.Effective{}, false, fmt.Errorf("cache: get effective permissions: %w", err)
	}
	e, written, err := decodeEffective(b)
	if err != nil {
		return rbac.Effective{}, false, fmt.Errorf("cache: get effective permissions: %w", err)
	}
	if written != current {
		return rbac.Effective{}, false, nil
	}
	return e, true, nil
}

// Generation is the invalidation epoch of a project's entries: it changes
// every time InvalidateProject / InvalidateAll runs. A caller reads it BEFORE
// it reads L3 and passes it to Set, so a result computed from data that an
// invalidation has since overtaken is never served (design doc 6.5: without
// this, a Set that lands after the invalidation re-caches the old
// permissions for the whole TTL). The zero value is the epoch of a project
// that has never been invalidated.
type Generation struct {
	project int64
	global  int64
}

// NewGeneration builds a Generation, for callers that stand in for the cache.
func NewGeneration(project, global int64) Generation {
	return Generation{project: project, global: global}
}

// Global is the epoch InvalidateAll bumps. A caller holding its own copy of
// data such an invalidation is about reloads it when this has moved on.
func (g Generation) Global() int64 { return g.global }

func generationFrom(project, global *valkeycompat.StringCmd) (Generation, error) {
	p, err := counterValue(project)
	if err != nil {
		return Generation{}, err
	}
	g, err := counterValue(global)
	if err != nil {
		return Generation{}, err
	}
	return Generation{project: p, global: g}, nil
}

// counterValue reads an INCR counter; an absent key is epoch 0.
func counterValue(cmd *valkeycompat.StringCmd) (int64, error) {
	n, err := cmd.Int64()
	if errors.Is(err, valkeycompat.Nil) {
		return 0, nil
	}
	return n, err
}

// Generation returns projectID's current epoch. See the Generation type.
func (c *EffectivePermissionsCache) Generation(ctx context.Context, projectID string) (Generation, error) {
	pipe := c.client.Pipeline()
	projGen := pipe.Get(ctx, projectGenerationKey(projectID))
	allGen := pipe.Get(ctx, globalGenerationKey)
	_, _ = pipe.Exec(ctx)
	g, err := generationFrom(projGen, allGen)
	if err != nil {
		return Generation{}, fmt.Errorf("cache: read generation for project %s: %w", projectID, err)
	}
	return g, nil
}

// Set writes e to the L2 cache for principal within projectID with the
// cache's TTL (invalidation stays push-based; the TTL is the safety net).
// It also records the key in the project's index SET so invalidation can
// find a project's entries without scanning the whole keyspace. The index
// and the project registry live twice as long as an entry so they outlive
// every key they point at.
//
// gen is the epoch read before e was computed. If the project was invalidated
// since, the entry is stored under the old epoch and Get treats it as a miss.
func (c *EffectivePermissionsCache) Set(ctx context.Context, projectID string, principal rbac.Principal, e rbac.Effective, gen Generation) error {
	key := effectivePermissionsKey(projectID, principal)
	idx := projectIndexKey(projectID)
	pipe := c.client.Pipeline()
	pipe.Set(ctx, key, encodeEffective(e, gen), c.ttl)
	pipe.SAdd(ctx, idx, key)
	pipe.Expire(ctx, idx, 2*c.ttl)
	pipe.SAdd(ctx, projectRegistryKey, projectID)
	pipe.Expire(ctx, projectRegistryKey, 2*c.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("cache: set effective permissions: %w", err)
	}
	return nil
}

// An entry is the epoch it was computed under (two big-endian int64: project,
// global), the granted set's byte length (4 bytes, big endian), the granted
// set, then the service-disabled set (ADR-0100). pre-release: there is no
// reader for the earlier formats, so a deploy discards L2.
const (
	effectiveGenerationSize   = 16
	effectiveLengthPrefixSize = 4
	effectiveHeaderSize       = effectiveGenerationSize + effectiveLengthPrefixSize
)

func encodeEffective(e rbac.Effective, gen Generation) []byte {
	granted := e.Granted.Bytes()
	disabled := e.ServiceDisabled.Bytes()
	out := make([]byte, effectiveHeaderSize, effectiveHeaderSize+len(granted)+len(disabled))
	binary.BigEndian.PutUint64(out, uint64(gen.project))
	binary.BigEndian.PutUint64(out[8:], uint64(gen.global))
	binary.BigEndian.PutUint32(out[effectiveGenerationSize:], uint32(len(granted)))
	out = append(out, granted...)
	return append(out, disabled...)
}

// decodeEffective rejects an entry whose length prefix overruns the payload
// rather than guessing, so a corrupt value is never read as a permission set.
func decodeEffective(b []byte) (rbac.Effective, Generation, error) {
	if len(b) < effectiveHeaderSize {
		return rbac.Effective{}, Generation{}, fmt.Errorf("corrupt effective permissions entry: %d bytes", len(b))
	}
	gen := Generation{
		project: int64(binary.BigEndian.Uint64(b)),
		global:  int64(binary.BigEndian.Uint64(b[8:])),
	}
	grantedLen := int(binary.BigEndian.Uint32(b[effectiveGenerationSize:]))
	rest := b[effectiveHeaderSize:]
	if grantedLen > len(rest) {
		return rbac.Effective{}, Generation{}, fmt.Errorf("corrupt effective permissions entry: granted length %d exceeds %d payload bytes", grantedLen, len(rest))
	}
	return rbac.Effective{
		Granted:         rbac.PermissionSetFromBytes(rest[:grantedLen]),
		ServiceDisabled: rbac.PermissionSetFromBytes(rest[grantedLen:]),
	}, gen, nil
}

// InvalidateProject deletes every cached effective-permissions entry for
// projectID, regardless of principal_type/principal_id (design doc 6.5:
// "Principal単位の個別無効化はせず、Project単位でまとめて無効化する簡易方式").
// Callers are IAM Admin write paths (RoleBinding create/delete,
// group_members add/remove). The keys come from the project's index SET
// (SMEMBERS), so the cost is proportional to that project's entries rather
// than to the whole keyspace as a SCAN would be. Only the members that were
// read are removed from the index, so a Set that lands concurrently stays
// indexed. Each key is deleted by its own single-key Del inside a Pipeline:
// valkey-go's multi-key Del panics when keys hash to different slots.
//
// A failed attempt is retried with doubling backoff (WithInvalidateRetry),
// because the write that triggered the invalidation has already committed
// and a stale entry otherwise survives until its TTL. The operation is
// idempotent, so re-running it is safe.
func (c *EffectivePermissionsCache) InvalidateProject(ctx context.Context, projectID string) error {
	var err error
	wait := c.invalidateBackoff
	for attempt := 1; ; attempt++ {
		if err = c.invalidateProjectOnce(ctx, projectID); err == nil {
			return nil
		}
		if attempt >= c.invalidateAttempts {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
		wait *= 2
	}
}

func (c *EffectivePermissionsCache) invalidateProjectOnce(ctx context.Context, projectID string) error {
	// The epoch moves first and even when no entry exists: the race it closes
	// is a reader that is still computing, whose Set has no entry to delete.
	if err := c.bump(ctx, projectGenerationKey(projectID)); err != nil {
		return fmt.Errorf("cache: invalidate effective permissions for project %s: %w", projectID, err)
	}
	idx := projectIndexKey(projectID)
	keys, err := c.client.SMembers(ctx, idx).Result()
	if err != nil {
		return fmt.Errorf("cache: invalidate effective permissions for project %s: smembers: %w", projectID, err)
	}
	if len(keys) == 0 {
		return nil
	}
	members := make([]any, len(keys))
	pipe := c.client.Pipeline()
	for i, key := range keys {
		members[i] = key
		pipe.Del(ctx, key)
	}
	pipe.SRem(ctx, idx, members...)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("cache: invalidate effective permissions for project %s: %w", projectID, err)
	}
	return nil
}

// InvalidateAll deletes every cached effective-permissions entry, across
// every project. This is what a basic role's (admin/writer/reader)
// permission_bitmask change needs (IAM Admin's
// CatalogService.RegisterPermission, ADR-0029/0032): no single project_id can
// scope it. It walks the project registry and invalidates each project, so
// its cost is proportional to the entries that exist, not the keyspace.
func (c *EffectivePermissionsCache) InvalidateAll(ctx context.Context) error {
	// A project that has no index yet (a Set still in flight) is not in the
	// registry, so the global epoch covers it.
	if err := c.bump(ctx, globalGenerationKey); err != nil {
		return fmt.Errorf("cache: invalidate all effective permissions: %w", err)
	}
	projects, err := c.client.SMembers(ctx, projectRegistryKey).Result()
	if err != nil {
		return fmt.Errorf("cache: invalidate all effective permissions: smembers: %w", err)
	}
	for _, projectID := range projects {
		if err := c.InvalidateProject(ctx, projectID); err != nil {
			return fmt.Errorf("cache: invalidate all effective permissions: %w", err)
		}
	}
	if len(projects) == 0 {
		return nil
	}
	members := make([]any, len(projects))
	for i, p := range projects {
		members[i] = p
	}
	if err := c.client.SRem(ctx, projectRegistryKey, members...).Err(); err != nil {
		return fmt.Errorf("cache: invalidate all effective permissions: srem: %w", err)
	}
	return nil
}

// bump advances an epoch counter. The counter outlives every entry written
// under any earlier epoch (entries live ttl, the counter 2*ttl from its last
// bump), so an expired counter can never be mistaken for a live epoch.
func (c *EffectivePermissionsCache) bump(ctx context.Context, key string) error {
	pipe := c.client.Pipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 2*c.ttl)
	_, err := pipe.Exec(ctx)
	return err
}

// RoleFingerprint returns what SetRoleFingerprint last stored for roleID, or
// "" when nothing is stored. IAM Admin uses it to tell whether the cache has
// been invalidated since a shared role last changed (CF-28). It has no TTL:
// losing it only costs one extra InvalidateAll.
func (c *EffectivePermissionsCache) RoleFingerprint(ctx context.Context, roleID string) (string, error) {
	v, err := c.client.Get(ctx, roleFingerprintKey(roleID)).Result()
	if errors.Is(err, valkeycompat.Nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("cache: get role fingerprint %s: %w", roleID, err)
	}
	return v, nil
}

// SetRoleFingerprint records the permissions of roleID the cache was last
// invalidated for.
func (c *EffectivePermissionsCache) SetRoleFingerprint(ctx context.Context, roleID, fingerprint string) error {
	if err := c.client.Set(ctx, roleFingerprintKey(roleID), fingerprint, 0).Err(); err != nil {
		return fmt.Errorf("cache: set role fingerprint %s: %w", roleID, err)
	}
	return nil
}

func roleFingerprintKey(roleID string) string {
	return valkeykey.IAM.Key("role_fingerprint", roleID)
}

func projectGenerationKey(projectID string) string {
	return valkeykey.IAM.Key("effective_perms_gen", projectID)
}

var globalGenerationKey = valkeykey.IAM.Key("effective_perms_gen_all")

// projectRegistryKey holds the IDs of projects that have an index SET.
var projectRegistryKey = valkeykey.IAM.Key("effective_perms_projects")

func projectIndexKey(projectID string) string {
	return valkeykey.IAM.Key("effective_perms_idx", projectID)
}

func effectivePermissionsKey(projectID string, principal rbac.Principal) string {
	return valkeykey.IAM.Key("effective_perms", projectID, principalTypeToCacheKey(principal.Type), principal.ID)
}

// principalTypeToCacheKey mirrors db/repo's principalTypeToDB mapping
// (role_bindings.principal_type / group_members.member_type), kept as its
// own copy here so this package does not depend on db/repo's internals for a
// three-case mapping.
func principalTypeToCacheKey(pt rbac.PrincipalType) string {
	switch pt {
	case rbac.PrincipalUser:
		return "user"
	case rbac.PrincipalServiceAccount:
		return "service_account"
	case rbac.PrincipalGroup:
		return "group"
	case rbac.PrincipalProjectAgent:
		return "project_agent"
	default:
		return "unknown"
	}
}
