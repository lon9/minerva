package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrMCPClientOwned is returned when a second User tries to consent to an
	// MCP client that is already another User's.
	ErrMCPClientOwned = errors.New("repo: mcp client belongs to another user")
	// ErrMCPClientLimit is returned when a User already has as many MCP clients
	// as allowed.
	ErrMCPClientLimit = errors.New("repo: mcp client limit reached")
)

// touchInterval is how stale last_used_at may get before Touch rewrites it.
const touchInterval = "1 hour"

// MCPClient is one mcp_clients row (ADR-0165).
type MCPClient struct {
	ClientID    string
	Name        string
	CreatedAt   time.Time
	ConsentedAt *time.Time
	LastUsedAt  *time.Time
}

// MCPClientRepository persists the MCP clients registered with minerva.
type MCPClientRepository struct {
	db *pgxpool.Pool
}

func NewMCPClientRepository(db *pgxpool.Pool) *MCPClientRepository {
	return &MCPClientRepository{db: db}
}

// Create records a newly registered client, not yet any User's.
func (r *MCPClientRepository) Create(ctx context.Context, clientID, name string) error {
	if _, err := r.db.Exec(ctx, `INSERT INTO mcp_clients (client_id, name) VALUES ($1, $2)`, clientID, name); err != nil {
		return fmt.Errorf("repo: create mcp client: %w", err)
	}
	return nil
}

// Claim makes clientID the client of userID, who has just consented to it, unless
// that would give the User more than limit clients. Consenting again to one's own
// client succeeds. It returns ErrNotFound for a client that was never registered
// and ErrMCPClientOwned for another User's.
func (r *MCPClientRepository) Claim(ctx context.Context, clientID, userID string, limit int) error {
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		// Serializes one User's consents, so concurrent ones cannot all pass
		// the count below.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('mcp_clients:' || $1::text, 0))`, userID); err != nil {
			return err
		}
		var owner *string
		err := tx.QueryRow(ctx, `SELECT user_id::text FROM mcp_clients WHERE client_id = $1 FOR UPDATE`, clientID).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if owner != nil {
			if *owner != userID {
				return ErrMCPClientOwned
			}
			return nil
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM mcp_clients WHERE user_id = $1`, userID).Scan(&count); err != nil {
			return err
		}
		if count >= limit {
			return ErrMCPClientLimit
		}
		_, err = tx.Exec(ctx, `UPDATE mcp_clients SET user_id = $2, consented_at = now() WHERE client_id = $1`, clientID, userID)
		return err
	})
	if err != nil {
		return fmt.Errorf("repo: claim mcp client: %w", err)
	}
	return nil
}

// Touch records that a token was issued to clientID. It does nothing for a client
// that is not an MCP client, or that was touched recently.
func (r *MCPClientRepository) Touch(ctx context.Context, clientID string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE mcp_clients SET last_used_at = now()
		WHERE client_id = $1 AND user_id IS NOT NULL
			AND (last_used_at IS NULL OR last_used_at < now() - $2::text::interval)`, clientID, touchInterval)
	if err != nil {
		return fmt.Errorf("repo: touch mcp client: %w", err)
	}
	return nil
}

const mcpClientColumns = `client_id, name, created_at, consented_at, last_used_at`

func scanMCPClient(row pgx.CollectableRow) (MCPClient, error) {
	var c MCPClient
	err := row.Scan(&c.ClientID, &c.Name, &c.CreatedAt, &c.ConsentedAt, &c.LastUsedAt)
	return c, err
}

// ListByUser returns userID's clients, newest first. There are at most as many as
// the limit Claim enforces, so it does not page.
func (r *MCPClientRepository) ListByUser(ctx context.Context, userID string) ([]MCPClient, error) {
	rows, err := r.db.Query(ctx, `SELECT `+mcpClientColumns+` FROM mcp_clients WHERE user_id = $1 ORDER BY consented_at DESC, client_id`, userID)
	if err != nil {
		return nil, fmt.Errorf("repo: list mcp clients: %w", err)
	}
	clients, err := pgx.CollectRows(rows, scanMCPClient)
	if err != nil {
		return nil, fmt.Errorf("repo: list mcp clients: %w", err)
	}
	return clients, nil
}

// GetByUser returns userID's client clientID, or ErrNotFound.
func (r *MCPClientRepository) GetByUser(ctx context.Context, userID, clientID string) (MCPClient, error) {
	rows, err := r.db.Query(ctx, `SELECT `+mcpClientColumns+` FROM mcp_clients WHERE user_id = $1 AND client_id = $2`, userID, clientID)
	if err != nil {
		return MCPClient{}, fmt.Errorf("repo: get mcp client: %w", err)
	}
	client, err := pgx.CollectExactlyOneRow(rows, scanMCPClient)
	if errors.Is(err, pgx.ErrNoRows) {
		return MCPClient{}, ErrNotFound
	}
	if err != nil {
		return MCPClient{}, fmt.Errorf("repo: get mcp client: %w", err)
	}
	return client, nil
}

// ListExpired returns up to limit clients to remove: never consented and
// registered before unconsentedBefore, or not used since unusedBefore.
func (r *MCPClientRepository) ListExpired(ctx context.Context, unconsentedBefore, unusedBefore time.Time, limit int) ([]string, error) {
	rows, err := r.db.Query(ctx, `
		SELECT client_id FROM mcp_clients
		WHERE (user_id IS NULL AND created_at < $1)
			OR (user_id IS NOT NULL AND COALESCE(last_used_at, consented_at) < $2)
		ORDER BY created_at
		LIMIT $3`, unconsentedBefore, unusedBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("repo: list expired mcp clients: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("repo: list expired mcp clients: %w", err)
	}
	return ids, nil
}

// Delete removes the record of clientID. A missing one is not an error.
func (r *MCPClientRepository) Delete(ctx context.Context, clientID string) error {
	if _, err := r.db.Exec(ctx, `DELETE FROM mcp_clients WHERE client_id = $1`, clientID); err != nil {
		return fmt.Errorf("repo: delete mcp client: %w", err)
	}
	return nil
}

// RevokedMCPClient is a client its User removed (ADR-0169).
type RevokedMCPClient struct {
	UserID   string
	ClientID string
}

// Revoke records that userID removed clientID. Recording it again is not an error.
func (r *MCPClientRepository) Revoke(ctx context.Context, userID, clientID string) error {
	if _, err := r.db.Exec(ctx, `INSERT INTO revoked_mcp_clients (client_id, user_id) VALUES ($1, $2) ON CONFLICT (client_id) DO NOTHING`, clientID, userID); err != nil {
		return fmt.Errorf("repo: revoke mcp client: %w", err)
	}
	return nil
}

// ListRevoked returns every revocation still kept.
func (r *MCPClientRepository) ListRevoked(ctx context.Context) ([]RevokedMCPClient, error) {
	rows, err := r.db.Query(ctx, `SELECT user_id::text, client_id FROM revoked_mcp_clients`)
	if err != nil {
		return nil, fmt.Errorf("repo: list revoked mcp clients: %w", err)
	}
	revoked, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RevokedMCPClient])
	if err != nil {
		return nil, fmt.Errorf("repo: list revoked mcp clients: %w", err)
	}
	return revoked, nil
}

// PurgeRevoked forgets the revocations made before the given time, except those
// of a client that still has its record: its removal did not finish, so it may
// still be issued tokens.
func (r *MCPClientRepository) PurgeRevoked(ctx context.Context, before time.Time) error {
	if _, err := r.db.Exec(ctx, `
		DELETE FROM revoked_mcp_clients v
		WHERE revoked_at < $1 AND NOT EXISTS (SELECT 1 FROM mcp_clients c WHERE c.client_id = v.client_id)`, before); err != nil {
		return fmt.Errorf("repo: purge revoked mcp clients: %w", err)
	}
	return nil
}
