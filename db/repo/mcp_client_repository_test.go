package repo_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

const testClientLimit = 2

func newMCPClients(t *testing.T) (*pgxpool.Pool, *repo.MCPClientRepository) {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	return pool, repo.NewMCPClientRepository(pool)
}

func newTestUser(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return id
}

func registerClient(t *testing.T, r *repo.MCPClientRepository, id string) {
	t.Helper()
	if err := r.Create(context.Background(), id, "name of "+id); err != nil {
		t.Fatalf("Create(%s): %v", id, err)
	}
}

func TestMCPClientRepository_ClaimRecordsTheUser(t *testing.T) {
	ctx := context.Background()
	pool, r := newMCPClients(t)
	user := newTestUser(t, pool)
	registerClient(t, r, "c-1")

	if err := r.Claim(ctx, "c-1", user, testClientLimit); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	// Signing in again with the same client is not a new client.
	if err := r.Claim(ctx, "c-1", user, testClientLimit); err != nil {
		t.Fatalf("second Claim: %v", err)
	}

	got, err := r.ListByUser(ctx, user)
	if err != nil {
		t.Fatalf("ListByUser: %v", err)
	}
	if len(got) != 1 || got[0].ClientID != "c-1" || got[0].Name != "name of c-1" || got[0].ConsentedAt == nil || got[0].LastUsedAt != nil {
		t.Fatalf("ListByUser = %+v", got)
	}
}

func TestMCPClientRepository_ClaimRefusals(t *testing.T) {
	ctx := context.Background()
	pool, r := newMCPClients(t)
	user, other := newTestUser(t, pool), newTestUser(t, pool)
	for i := range testClientLimit + 1 {
		registerClient(t, r, fmt.Sprintf("c-%d", i))
	}
	for i := range testClientLimit {
		if err := r.Claim(ctx, fmt.Sprintf("c-%d", i), user, testClientLimit); err != nil {
			t.Fatalf("Claim: %v", err)
		}
	}

	cases := map[string]struct {
		clientID, userID string
		want             error
	}{
		"over the limit":          {"c-2", user, repo.ErrMCPClientLimit},
		"another user's client":   {"c-0", other, repo.ErrMCPClientOwned},
		"not registered":          {"nobody", other, repo.ErrNotFound},
		"re-consent at the limit": {"c-0", user, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := r.Claim(ctx, tc.clientID, tc.userID, testClientLimit); !errors.Is(err, tc.want) {
				t.Errorf("Claim = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestMCPClientRepository_ConcurrentClaimsStayWithinTheLimit(t *testing.T) {
	ctx := context.Background()
	pool, r := newMCPClients(t)
	user := newTestUser(t, pool)
	const clients = 8
	for i := range clients {
		registerClient(t, r, fmt.Sprintf("c-%d", i))
	}

	results := make(chan error, clients)
	for i := range clients {
		go func() { results <- r.Claim(ctx, fmt.Sprintf("c-%d", i), user, testClientLimit) }()
	}
	accepted := 0
	for range clients {
		if err := <-results; err == nil {
			accepted++
		} else if !errors.Is(err, repo.ErrMCPClientLimit) {
			t.Errorf("Claim: %v", err)
		}
	}
	if accepted != testClientLimit {
		t.Fatalf("accepted = %d, want %d", accepted, testClientLimit)
	}
}

func TestMCPClientRepository_TouchAndExpired(t *testing.T) {
	ctx := context.Background()
	pool, r := newMCPClients(t)
	user := newTestUser(t, pool)
	for _, id := range []string{"never-consented", "fresh-unconsented", "idle", "used", "consented-idle"} {
		registerClient(t, r, id)
	}
	for _, id := range []string{"idle", "used", "consented-idle"} {
		if err := r.Claim(ctx, id, user, 10); err != nil {
			t.Fatalf("Claim: %v", err)
		}
	}
	exec := func(sql string) {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	exec(`UPDATE mcp_clients SET created_at = now() - interval '25 hours' WHERE client_id <> 'fresh-unconsented'`)
	exec(`UPDATE mcp_clients SET consented_at = now() - interval '40 days' WHERE client_id IN ('idle', 'used', 'consented-idle')`)
	exec(`UPDATE mcp_clients SET last_used_at = now() - interval '31 days' WHERE client_id IN ('idle', 'used')`)
	if err := r.Touch(ctx, "used"); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	// A client that is not an MCP client is not an error.
	if err := r.Touch(ctx, "web-console"); err != nil {
		t.Fatalf("Touch of an unknown client: %v", err)
	}

	got, err := r.ListExpired(ctx, time.Now().Add(-24*time.Hour), time.Now().Add(-30*24*time.Hour), 10)
	if err != nil {
		t.Fatalf("ListExpired: %v", err)
	}
	slices.Sort(got)
	if want := []string{"consented-idle", "idle", "never-consented"}; !slices.Equal(got, want) {
		t.Fatalf("ListExpired = %v, want %v", got, want)
	}
}

func TestMCPClientRepository_Delete(t *testing.T) {
	ctx := context.Background()
	pool, r := newMCPClients(t)
	user := newTestUser(t, pool)
	registerClient(t, r, "c-1")
	if err := r.Claim(ctx, "c-1", user, testClientLimit); err != nil {
		t.Fatalf("Claim: %v", err)
	}

	if _, err := r.GetByUser(ctx, newTestUser(t, pool), "c-1"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("GetByUser of another user = %v, want ErrNotFound", err)
	}
	if _, err := r.GetByUser(ctx, user, "c-1"); err != nil {
		t.Errorf("GetByUser: %v", err)
	}
	if err := r.Delete(ctx, "c-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := r.GetByUser(ctx, user, "c-1"); !errors.Is(err, repo.ErrNotFound) {
		t.Errorf("GetByUser after delete = %v, want ErrNotFound", err)
	}
}

// A revoked client stays listed after its record is gone, and is forgotten only
// once the retention has passed and the record is gone (ADR-0169).
func TestMCPClientRepository_RevokedClientsAreListedUntilPurged(t *testing.T) {
	ctx := context.Background()
	pool, r := newMCPClients(t)
	user := newTestUser(t, pool)
	registerClient(t, r, "c-gone")
	registerClient(t, r, "c-kept")
	for _, id := range []string{"c-gone", "c-kept", "c-gone"} { // revoking twice is fine
		if err := r.Revoke(ctx, user, id); err != nil {
			t.Fatalf("Revoke(%s): %v", id, err)
		}
	}
	if err := r.Delete(ctx, "c-gone"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	got, err := r.ListRevoked(ctx)
	if err != nil {
		t.Fatalf("ListRevoked: %v", err)
	}
	if len(got) != 2 || !slices.Contains(got, repo.RevokedMCPClient{UserID: user, ClientID: "c-gone"}) {
		t.Fatalf("ListRevoked = %+v", got)
	}

	if err := r.PurgeRevoked(ctx, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("PurgeRevoked (too early): %v", err)
	}
	if got, _ = r.ListRevoked(ctx); len(got) != 2 {
		t.Fatalf("a recent revocation was purged: %+v", got)
	}
	if err := r.PurgeRevoked(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("PurgeRevoked: %v", err)
	}
	got, err = r.ListRevoked(ctx)
	if err != nil {
		t.Fatalf("ListRevoked: %v", err)
	}
	// c-kept still has its record: its removal did not finish.
	if want := []repo.RevokedMCPClient{{UserID: user, ClientID: "c-kept"}}; !slices.Equal(got, want) {
		t.Fatalf("ListRevoked = %+v, want %+v", got, want)
	}
}
