package routingrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// BlockedHostname is one operator-blocked hostname (exact match only).
type BlockedHostname struct {
	Hostname  string
	Reason    string
	CreatedAt time.Time
}

// BlockedHostnameRepository is the blocked_hostnames repository.
type BlockedHostnameRepository struct {
	pool *pgxpool.Pool
}

// NewBlockedHostnameRepository wires a BlockedHostnameRepository.
func NewBlockedHostnameRepository(pool *pgxpool.Pool) *BlockedHostnameRepository {
	return &BlockedHostnameRepository{pool: pool}
}

// Block registers hostname. It is idempotent: blocking an already blocked
// hostname returns the existing entry and keeps its original reason.
func (r *BlockedHostnameRepository) Block(ctx context.Context, hostname, reason string) (BlockedHostname, error) {
	var b BlockedHostname
	err := r.pool.QueryRow(ctx,
		`INSERT INTO blocked_hostnames (hostname, reason) VALUES ($1, $2)
		 ON CONFLICT (hostname) DO UPDATE SET hostname = blocked_hostnames.hostname
		 RETURNING hostname, reason, created_at`,
		hostname, reason).Scan(&b.Hostname, &b.Reason, &b.CreatedAt)
	if err != nil {
		return BlockedHostname{}, fmt.Errorf("routingrepo: block hostname: %w", err)
	}
	return b, nil
}

// Unblock removes hostname from the blocklist. Unblocking an unknown hostname
// is a no-op.
func (r *BlockedHostnameRepository) Unblock(ctx context.Context, hostname string) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM blocked_hostnames WHERE hostname = $1`, hostname); err != nil {
		return fmt.Errorf("routingrepo: unblock hostname: %w", err)
	}
	return nil
}

// IsBlocked reports whether hostname itself (not a parent or child) is blocked.
func (r *BlockedHostnameRepository) IsBlocked(ctx context.Context, hostname string) (bool, error) {
	var blocked bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM blocked_hostnames WHERE hostname = $1)`, hostname).Scan(&blocked)
	if err != nil {
		return false, fmt.Errorf("routingrepo: check blocked hostname: %w", err)
	}
	return blocked, nil
}

// List returns up to pageSize entries ordered by hostname, after pageToken (the
// previous page's last hostname). nextPageToken is empty on the last page.
func (r *BlockedHostnameRepository) List(ctx context.Context, pageSize int, pageToken string) (entries []BlockedHostname, nextPageToken string, err error) {
	rows, err := r.pool.Query(ctx,
		`SELECT hostname, reason, created_at FROM blocked_hostnames
		 WHERE hostname > $1 ORDER BY hostname LIMIT $2`, pageToken, pageSize)
	if err != nil {
		return nil, "", fmt.Errorf("routingrepo: list blocked hostnames: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b BlockedHostname
		if err := rows.Scan(&b.Hostname, &b.Reason, &b.CreatedAt); err != nil {
			return nil, "", fmt.Errorf("routingrepo: scan blocked hostname: %w", err)
		}
		entries = append(entries, b)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("routingrepo: list blocked hostnames: %w", err)
	}
	if pageSize > 0 && len(entries) == pageSize {
		nextPageToken = entries[len(entries)-1].Hostname
	}
	return entries, nextPageToken, nil
}
