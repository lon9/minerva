package authz

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// revokedClientsTTL bounds how long the set of removed MCP clients is served
// from memory: an agent is stopped within this time (ADR-0169).
const revokedClientsTTL = 5 * time.Second

// revokedMCPClientLister is the subset of *repo.MCPClientRepository the deny needs.
type revokedMCPClientLister interface {
	ListRevoked(ctx context.Context) ([]repo.RevokedMCPClient, error)
}

// revokedClients is an in-process TTL cache of the removed MCP clients, built
// like deactivatedUsers.
type revokedClients struct {
	mu        sync.Mutex
	lister    revokedMCPClientLister
	expiresAt time.Time
	set       map[repo.RevokedMCPClient]struct{}
}

// WithRevokedMCPClients denies the MCP clients their Users removed. A failed
// read fails closed.
func WithRevokedMCPClients(lister revokedMCPClientLister) Option {
	return func(s *Service) { s.revoked = &revokedClients{lister: lister} }
}

// ClientRevoked reports whether principal, a user, removed the MCP client
// clientID.
func (s *Service) ClientRevoked(ctx context.Context, principal rbac.Principal, clientID string) (bool, error) {
	if s.revoked == nil || principal.Type != rbac.PrincipalUser || clientID == "" {
		return false, nil
	}
	c := s.revoked
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.set == nil || !s.now().Before(c.expiresAt) {
		clients, err := c.lister.ListRevoked(ctx)
		if err != nil {
			return false, fmt.Errorf("authz: read removed MCP clients: %w", err)
		}
		set := make(map[repo.RevokedMCPClient]struct{}, len(clients))
		for _, client := range clients {
			set[client] = struct{}{}
		}
		c.set, c.expiresAt = set, s.now().Add(revokedClientsTTL)
	}
	_, revoked := c.set[repo.RevokedMCPClient{UserID: principal.ID, ClientID: clientID}]
	return revoked, nil
}
