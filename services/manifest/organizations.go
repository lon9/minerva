package manifest

import (
	"context"
	"sync"
	"time"
)

// organizationOwner is the role that may publish and withdraw.
const organizationOwner = "owner"

// Organizations answers which Organization a Project belongs to, what a
// principal is in it and whether the Project is on its way out (ADR-0179
// decision 5). All are asked with the service's own identity, never the
// caller's token.
type Organizations interface {
	// OrganizationOf returns "" for a Project that has none.
	OrganizationOf(ctx context.Context, projectID string) (string, error)
	// Role returns "" for a principal that is no member.
	Role(ctx context.Context, organizationID, principalID string) (string, error)
	// Closing reports whether the Project's deletion was requested or has begun.
	Closing(ctx context.Context, projectID string) (bool, error)
}

// maxCachedProjects bounds the cache; it is emptied when full.
const maxCachedProjects = 10_000

// cachedOrganizations remembers the Organization of a Project, which every
// read of templates asks for. Roles and deletion state are not kept: a removed
// owner, or a Project being deleted, must not be able to publish.
type cachedOrganizations struct {
	Organizations
	ttl time.Duration
	now func() time.Time

	mu      sync.Mutex
	entries map[string]cachedOrganization
}

type cachedOrganization struct {
	id      string
	expires time.Time
}

// CacheOrganizations keeps each Project's Organization for ttl.
func CacheOrganizations(inner Organizations, ttl time.Duration, now func() time.Time) Organizations {
	return &cachedOrganizations{Organizations: inner, ttl: ttl, now: now, entries: map[string]cachedOrganization{}}
}

func (c *cachedOrganizations) OrganizationOf(ctx context.Context, projectID string) (string, error) {
	c.mu.Lock()
	entry, ok := c.entries[projectID]
	c.mu.Unlock()
	if ok && c.now().Before(entry.expires) {
		return entry.id, nil
	}
	id, err := c.Organizations.OrganizationOf(ctx, projectID)
	if err != nil || id == "" {
		return id, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedProjects {
		clear(c.entries)
	}
	c.entries[projectID] = cachedOrganization{id: id, expires: c.now().Add(c.ttl)}
	return id, nil
}
