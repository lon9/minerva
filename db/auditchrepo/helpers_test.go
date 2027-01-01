package auditchrepo_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditch"
	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/db/auditchrepo"
)

// baseTime is well inside the ('90d', 202609) partition used by every test.
var baseTime = time.Date(2026, 9, 21, 12, 0, 0, 123_000_000, time.UTC)

// fixture is a migrated single-node ClickHouse plus the connections the
// repository is meant to run with: the least-privilege runtime user, so the
// tests also prove INSERT/SELECT is all the repository needs (4.4節).
type fixture struct {
	srv     *chdbtest.Server
	runtime driver.Conn
	repo    *auditchrepo.EventRepository
}

// newFixture starts ClickHouse and Postgres and applies the embedded
// migrations as the migration user, exactly as `audit-admin migrate` will.
func newFixture(t testing.TB) *fixture {
	t.Helper()
	srv := chdbtest.NewClickHouse(t)
	pool := auditdbtest.NewPostgres(t)
	migrate := srv.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword)
	if err := auditch.Apply(context.Background(), migrate, pool); err != nil {
		t.Fatalf("apply embedded migrations: %v", err)
	}
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	return &fixture{srv: srv, runtime: runtime, repo: auditchrepo.NewEventRepository(runtime)}
}

// project returns a project_id unique to the (sub)test, so subtests can share
// one ClickHouse container without seeing each other's rows.
func project(t *testing.T) string {
	return "proj-" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
}

// eventID returns a 26-character ID (audit_events.id is FixedString(26)); a
// larger n sorts later, like a ULID.
func eventID(n int) string { return fmt.Sprintf("%026d", n) }

// newEvent builds a valid event with sensible defaults.
func newEvent(projectID string, n int, occurredAt time.Time) auditchrepo.Event {
	return auditchrepo.Event{
		ID:             eventID(n),
		ProjectID:      projectID,
		OccurredAt:     occurredAt,
		ActorType:      "user",
		ActorID:        "user-1",
		Action:         "iam.rolebindings.create",
		ResourceType:   "role_binding",
		ResourceID:     "rb-1",
		Outcome:        "success",
		RetentionClass: "90d",
		SourceService:  "iam-admin",
		TraceID:        "trace-1",
		RequestID:      "req-1",
		Metadata:       `{"k":"v"}`,
	}
}

// insert writes events as one batch and fails the test on error.
func insert(t testing.TB, f *fixture, token string, events ...auditchrepo.Event) {
	t.Helper()
	if err := f.repo.BatchInsert(context.Background(), events, token); err != nil {
		t.Fatalf("batch insert (%s): %v", token, err)
	}
}

// physicalRows counts stored rows for a project, duplicates included.
func physicalRows(t testing.TB, conn driver.Conn, projectID string) uint64 {
	t.Helper()
	var n uint64
	if err := conn.QueryRow(context.Background(),
		`SELECT count() FROM audit.audit_events WHERE project_id = ?`, projectID).Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func ids(events []auditchrepo.Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.ID
	}
	return out
}
