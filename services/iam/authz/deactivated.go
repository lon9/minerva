package authz

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lon9/minerva/pkg/rbac"
)

// deactivatedUsersTTL bounds how long the set of deactivated users is served
// from memory. A deactivation is denied by IAM Authz within this time
// (ADR-0139); the set is tiny, so one query per TTL covers every check.
const deactivatedUsersTTL = 5 * time.Second

// deactivatedUserLister is the subset of *repo.UserRepository the deny needs.
type deactivatedUserLister interface {
	ListDeactivatedUserIDs(ctx context.Context) ([]string, error)
}

// deactivatedUsers is an in-process TTL cache of the deactivated user ids. The
// mutex is held across the query so callers racing at expiry coalesce into one.
type deactivatedUsers struct {
	mu        sync.Mutex
	lister    deactivatedUserLister
	expiresAt time.Time
	ids       map[string]struct{}
}

// WithDeactivatedUsers makes every check deny a deactivated user, whatever the
// L2 cache holds (ADR-0139): the deny is applied before L2 is consulted, so no
// cache invalidation is needed. A failed read fails closed.
func WithDeactivatedUsers(lister deactivatedUserLister) Option {
	return func(s *Service) { s.deactivated = &deactivatedUsers{lister: lister} }
}

// isDeactivated reports whether principal is a user that has been deactivated.
// Only users can be deactivated, so any other principal type is never denied.
func (s *Service) isDeactivated(ctx context.Context, principal rbac.Principal) (bool, error) {
	if s.deactivated == nil || principal.Type != rbac.PrincipalUser {
		return false, nil
	}
	d := s.deactivated
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ids == nil || !s.now().Before(d.expiresAt) {
		ids, err := d.lister.ListDeactivatedUserIDs(ctx)
		if err != nil {
			return false, fmt.Errorf("authz: read deactivated users: %w", err)
		}
		set := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			set[id] = struct{}{}
		}
		d.ids, d.expiresAt = set, s.now().Add(deactivatedUsersTTL)
	}
	_, denied := d.ids[principal.ID]
	return denied, nil
}
