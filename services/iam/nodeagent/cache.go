// Package nodeagent implements the IAM Authz Node Agent (design doc 6): a
// DaemonSet that exposes the same IamAuthzService gRPC interface as IAM Authz
// itself, backed by a node-local in-memory L1 cache in front of a forwarding
// call to the real IAM Authz on a miss.
package nodeagent

import (
	"container/list"
	"sync"
	"time"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// CacheKey identifies one resolved authorization decision: whether principal
// holds permissionKey within projectID (design doc 6.1's L1 row shape).
type CacheKey struct {
	ProjectID     string
	PrincipalType rbac.PrincipalType
	PrincipalID   string
	PermissionKey string
	// ClientID is the MCP client a single check was made for (ADR-0169).
	ClientID string
}

// Cache is the L1 in-memory cache (design doc 6.5): a TTL + LRU cache of
// resolved bool decisions, private to a single Node Agent process. It never
// interprets IAM's internal bit_index/bitmask representation - only
// permission_key strings and the bool result.
//
// Cache is safe for concurrent use, since it is shared across all gRPC
// handler goroutines within one Node Agent.
type Cache struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	entries  map[CacheKey]*list.Element
	order    *list.List // front = most recently used
}

type cacheEntry struct {
	key     CacheKey
	allowed bool
	// reason is why a denial happened (ADR-0100). DENY_REASON_UNSPECIFIED on a
	// denial means the reason is unknown - the entry came from a batch call,
	// which returns only bool - and a single CheckPermission must not answer
	// from it.
	reason iamv1.DenyReason
	// serviceID is the service to enable when reason is SERVICE_NOT_ENABLED.
	serviceID string
	expiresAt time.Time
}

// Option configures optional Cache behavior (currently just the clock, so
// tests can control TTL expiry deterministically).
type Option func(*Cache)

// WithClock overrides the clock Cache uses to evaluate TTL expiry. Defaults
// to time.Now.
func WithClock(now func() time.Time) Option {
	return func(c *Cache) { c.now = now }
}

// NewCache creates an L1 cache holding at most capacity entries, each valid
// for ttl after it was last written (design doc 6.5: TTL 5s / 100k entries in
// production).
func NewCache(capacity int, ttl time.Duration, opts ...Option) *Cache {
	c := &Cache{
		capacity: capacity,
		ttl:      ttl,
		now:      time.Now,
		entries:  make(map[CacheKey]*list.Element),
		order:    list.New(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Get returns the cached decision for key, if present and not expired. A
// hit refreshes key's LRU recency.
func (c *Cache) Get(key CacheKey) (allowed bool, ok bool) {
	allowed, _, _, ok = c.GetDecision(key)
	return allowed, ok
}

// GetDecision is Get that also returns the denial's reason (ADR-0100) and, for
// a service-not-enabled denial, the service to enable. reason is
// DENY_REASON_UNSPECIFIED for an allowed entry, and for a denial whose reason
// is unknown (see cacheEntry.reason).
func (c *Cache) GetDecision(key CacheKey) (allowed bool, reason iamv1.DenyReason, serviceID string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, found := c.entries[key]
	if !found {
		return false, iamv1.DenyReason_DENY_REASON_UNSPECIFIED, "", false
	}

	entry := elem.Value.(*cacheEntry)
	if c.now().After(entry.expiresAt) {
		c.removeLocked(elem)
		return false, iamv1.DenyReason_DENY_REASON_UNSPECIFIED, "", false
	}

	c.order.MoveToFront(elem)
	return entry.allowed, entry.reason, entry.serviceID, true
}

// Set stores allowed for key with no known denial reason, refreshing its TTL
// and LRU recency. If key is new and the cache is at capacity, the least
// recently used entry is evicted.
func (c *Cache) Set(key CacheKey, allowed bool) {
	c.SetDecision(key, allowed, iamv1.DenyReason_DENY_REASON_UNSPECIFIED, "")
}

// SetDecision is Set that also stores why a denial happened (ADR-0100).
func (c *Cache) SetDecision(key CacheKey, allowed bool, reason iamv1.DenyReason, serviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	expiresAt := c.now().Add(c.ttl)

	if elem, found := c.entries[key]; found {
		entry := elem.Value.(*cacheEntry)
		entry.allowed = allowed
		entry.reason = reason
		entry.serviceID = serviceID
		entry.expiresAt = expiresAt
		c.order.MoveToFront(elem)
		return
	}

	elem := c.order.PushFront(&cacheEntry{key: key, allowed: allowed, reason: reason, serviceID: serviceID, expiresAt: expiresAt})
	c.entries[key] = elem

	if c.order.Len() > c.capacity {
		c.removeLocked(c.order.Back())
	}
}

// removeLocked evicts elem from both the LRU list and the lookup map. Callers
// must hold c.mu.
func (c *Cache) removeLocked(elem *list.Element) {
	entry := elem.Value.(*cacheEntry)
	delete(c.entries, entry.key)
	c.order.Remove(elem)
}
