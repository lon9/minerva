package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const (
	// mcpUnconsentedTTL is how long a registered MCP client may wait for a
	// User's consent (ADR-0165).
	mcpUnconsentedTTL = 24 * time.Hour
	// mcpUnusedTTL is how long a User's MCP client may go without being issued
	// a token.
	mcpUnusedTTL = 30 * 24 * time.Hour
	// mcpReapBatch is how many expired clients are read at a time.
	mcpReapBatch = 100
	// mcpRevocationTTL is how long a stop is kept (ADR-0169). It outlasts the
	// longest Task (7 days), whose closing reads it.
	mcpRevocationTTL = 8 * 24 * time.Hour
)

type mcpClientStore interface {
	ListByUser(ctx context.Context, userID string) ([]repo.MCPClient, error)
	GetByUser(ctx context.Context, userID, clientID string) (repo.MCPClient, error)
	ListExpired(ctx context.Context, unconsentedBefore, unusedBefore time.Time, limit int) ([]string, error)
	Delete(ctx context.Context, clientID string) error
	Revoke(ctx context.Context, userID, clientID string) error
	PurgeRevoked(ctx context.Context, before time.Time) error
}

type mcpHydraClients interface {
	RevokeClientSessions(ctx context.Context, subject, clientID string) error
	DeleteClient(ctx context.Context, clientID string) error
}

// MCPClientService lists and removes the MCP clients registered with minerva.
type MCPClientService struct {
	store mcpClientStore
	hydra mcpHydraClients
}

func NewMCPClientService(store mcpClientStore, hydra mcpHydraClients) *MCPClientService {
	return &MCPClientService{store: store, hydra: hydra}
}

// List returns userID's clients.
func (s *MCPClientService) List(ctx context.Context, userID string) ([]repo.MCPClient, error) {
	return s.store.ListByUser(ctx, userID)
}

// Delete stops and removes userID's client: it records the stop, which refuses
// the access tokens already issued (ADR-0169), then removes its grants and
// refresh tokens, the Hydra client and the record. It returns repo.ErrNotFound
// for a client that is not userID's. The stop holds even when a later step
// fails; calling again finishes the removal.
func (s *MCPClientService) Delete(ctx context.Context, userID, clientID string) error {
	if _, err := s.store.GetByUser(ctx, userID, clientID); err != nil {
		return err
	}
	if err := s.store.Revoke(ctx, userID, clientID); err != nil {
		return fmt.Errorf("admin: stop mcp client: %w", err)
	}
	if err := s.hydra.RevokeClientSessions(ctx, userID, clientID); err != nil {
		return fmt.Errorf("admin: revoke mcp client grants: %w", err)
	}
	return s.remove(ctx, clientID)
}

// ReapExpired removes the clients nobody consented to and those gone unused,
// returning how many. It takes batches until none is left or a batch removes
// nothing. One that cannot be removed keeps its record for the next sweep and
// does not stop the others.
func (s *MCPClientService) ReapExpired(ctx context.Context, now time.Time) (int, error) {
	removed := 0
	var failed []error
	if err := s.store.PurgeRevoked(ctx, now.Add(-mcpRevocationTTL)); err != nil {
		failed = append(failed, err)
	}
	for {
		n, full, err := s.reapBatch(ctx, now)
		removed += n
		failed = append(failed, err)
		if !full || n == 0 {
			return removed, errors.Join(failed...)
		}
	}
}

// reapBatch removes one batch, reporting whether it was a full one.
func (s *MCPClientService) reapBatch(ctx context.Context, now time.Time) (removed int, full bool, err error) {
	ids, err := s.store.ListExpired(ctx, now.Add(-mcpUnconsentedTTL), now.Add(-mcpUnusedTTL), mcpReapBatch)
	if err != nil {
		return 0, false, err
	}
	var failed []error
	for _, id := range ids {
		if err := s.remove(ctx, id); err != nil {
			failed = append(failed, err)
			continue
		}
		removed++
	}
	return removed, len(ids) == mcpReapBatch, errors.Join(failed...)
}

// remove deletes the Hydra client before the record, so a failure leaves a
// record to retry from.
func (s *MCPClientService) remove(ctx context.Context, clientID string) error {
	if err := s.hydra.DeleteClient(ctx, clientID); err != nil && !errors.Is(err, hydralogin.ErrClientNotFound) {
		return fmt.Errorf("admin: delete mcp client %q: %w", clientID, err)
	}
	return s.store.Delete(ctx, clientID)
}
