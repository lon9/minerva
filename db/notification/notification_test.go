package notification_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	notification "github.com/lon9/minerva/db/notification"
	"github.com/lon9/minerva/db/notification/dbtest"
)

const uniqueViolation = "23505"
const checkViolation = "23514"
const foreignKeyViolation = "23503"

func sqlState(t *testing.T, err error) string {
	t.Helper()
	pgErr, ok := err.(*pgconn.PgError)
	if !ok {
		t.Fatalf("expected *pgconn.PgError, got %T: %v", err, err)
	}
	return pgErr.Code
}

// TestProjectDeletionLookupsAreIndexed guards the Project deletion cascade
// (OnProjectDeleted -> EventRepository.DeleteByProjectID). Without an index
// led by notification_events.project_id, finding a project's events scans the
// whole table on every call - and every retry, since a retry doubles as the
// cascade driver's poll. Without one led by notification_reads.
// notification_event_id, each deleted event's foreign-key check scans the
// whole reads table (the primary key leads with recipient_id, so it cannot
// serve that lookup).
func TestProjectDeletionLookupsAreIndexed(t *testing.T) {
	tests := []struct {
		table, leadingColumn string
	}{
		{"notification_events", "project_id"},
		{"notification_reads", "notification_event_id"},
	}
	for _, tc := range tests {
		t.Run(tc.table+"."+tc.leadingColumn, func(t *testing.T) {
			// Arrange
			pool := dbtest.NewPostgres(t)

			// Act
			var indexes int
			err := pool.QueryRow(context.Background(), `
				SELECT count(*)
				FROM pg_index i
				JOIN pg_class c ON c.oid = i.indrelid
				JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = i.indkey[0]
				WHERE c.relname = $1 AND a.attname = $2`,
				tc.table, tc.leadingColumn).Scan(&indexes)

			// Assert
			if err != nil {
				t.Fatalf("look up indexes: %v", err)
			}
			if indexes == 0 {
				t.Fatalf("%s has no index led by %s", tc.table, tc.leadingColumn)
			}
		})
	}
}

func insertEvent(t *testing.T, pool interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}, id, scope string) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		`INSERT INTO notification_events (id, event_type, source_service, scope, occurred_at, payload)
		 VALUES ($1, 'build.completed', 'build', $2, now(), '{}')`, id, scope)
	if err != nil {
		t.Fatalf("insert event %s: %v", id, err)
	}
}

func TestNotificationEventsRejectsUnknownScope(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act
	_, err := pool.Exec(context.Background(),
		`INSERT INTO notification_events (id, event_type, source_service, scope, occurred_at, payload)
		 VALUES ('e1', 'build.completed', 'build', 'BOGUS', now(), '{}')`)

	// Assert
	if err == nil {
		t.Fatal("expected check violation for scope 'BOGUS'")
	}
	if got := sqlState(t, err); got != checkViolation {
		t.Fatalf("sqlstate = %s, want %s", got, checkViolation)
	}
}

func TestNotificationEventsAcceptsEveryDocumentedScope(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()

	for _, scope := range []string{"PRINCIPAL", "PROJECT", "GLOBAL", "OPERATOR"} {
		// Act
		_, err := pool.Exec(ctx,
			`INSERT INTO notification_events (id, event_type, source_service, scope, occurred_at, payload)
			 VALUES ($1, 'build.completed', 'build', $2, now(), '{}')`,
			"scope-test-"+scope, scope)

		// Assert
		if err != nil {
			t.Errorf("scope %q rejected: %v", scope, err)
		}
	}
}

func TestNotificationRecipientsIsUniquePerEventAndRecipient(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()
	insertEvent(t, pool, "e1", "PROJECT")
	if _, err := pool.Exec(ctx, `INSERT INTO notification_recipients (notification_event_id, recipient_id) VALUES ('e1', 'user-1')`); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// Act
	_, err := pool.Exec(ctx, `INSERT INTO notification_recipients (notification_event_id, recipient_id) VALUES ('e1', 'user-1')`)

	// Assert
	if err == nil {
		t.Fatal("expected unique violation")
	}
	if got := sqlState(t, err); got != uniqueViolation {
		t.Fatalf("sqlstate = %s, want %s", got, uniqueViolation)
	}
}

func TestNotificationRecipientsReferencesAnExistingEvent(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act
	_, err := pool.Exec(context.Background(),
		`INSERT INTO notification_recipients (notification_event_id, recipient_id) VALUES ('missing-event', 'user-1')`)

	// Assert
	if err == nil {
		t.Fatal("expected foreign key violation for a missing notification_event_id")
	}
	if got := sqlState(t, err); got != foreignKeyViolation {
		t.Fatalf("sqlstate = %s, want %s", got, foreignKeyViolation)
	}
}

func TestNotificationReadsIsUniquePerRecipientAndEvent(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()
	insertEvent(t, pool, "e1", "GLOBAL")
	if _, err := pool.Exec(ctx, `INSERT INTO notification_reads (recipient_id, notification_event_id, read_at) VALUES ('user-1', 'e1', now())`); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// Act
	_, err := pool.Exec(ctx, `INSERT INTO notification_reads (recipient_id, notification_event_id, read_at) VALUES ('user-1', 'e1', now())`)

	// Assert
	if err == nil {
		t.Fatal("expected unique violation")
	}
	if got := sqlState(t, err); got != uniqueViolation {
		t.Fatalf("sqlstate = %s, want %s", got, uniqueViolation)
	}
}

func TestNotificationReadsReferencesAnExistingEvent(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act
	_, err := pool.Exec(context.Background(),
		`INSERT INTO notification_reads (recipient_id, notification_event_id, read_at) VALUES ('user-1', 'missing-event', now())`)

	// Assert
	if err == nil {
		t.Fatal("expected foreign key violation for a missing notification_event_id")
	}
	if got := sqlState(t, err); got != foreignKeyViolation {
		t.Fatalf("sqlstate = %s, want %s", got, foreignKeyViolation)
	}
}

func TestNotificationEventsHasScopeAndPrincipalIndex(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act: design doc 5章's unread-list query filters PRINCIPAL-scope rows by
	// (scope, principal_id); the index must exist and cover both columns.
	var indexdef string
	err := pool.QueryRow(context.Background(),
		`SELECT indexdef FROM pg_indexes WHERE indexname = 'notification_events_scope_principal_id_idx'`,
	).Scan(&indexdef)

	// Assert
	if err != nil {
		t.Fatalf("query pg_indexes: %v", err)
	}
	if !strings.Contains(indexdef, "(scope, principal_id)") {
		t.Fatalf("indexdef = %q, want it to cover (scope, principal_id)", indexdef)
	}
}

func TestNotificationEventsHasOccurredAtIndex(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act
	var indexdef string
	err := pool.QueryRow(context.Background(),
		`SELECT indexdef FROM pg_indexes WHERE indexname = 'notification_events_occurred_at_idx'`,
	).Scan(&indexdef)

	// Assert
	if err != nil {
		t.Fatalf("query pg_indexes: %v", err)
	}
	if !strings.Contains(indexdef, "(occurred_at)") {
		t.Fatalf("indexdef = %q, want it to cover (occurred_at)", indexdef)
	}
}

func TestNotificationRecipientsHasRecipientFirstIndex(t *testing.T) {
	// Arrange: the primary key is (notification_event_id, recipient_id), the
	// opposite order, so a dedicated index is needed for lookups by recipient
	// (design doc 5章's unread-list query).
	pool := dbtest.NewPostgres(t)

	// Act
	var indexdef string
	err := pool.QueryRow(context.Background(),
		`SELECT indexdef FROM pg_indexes WHERE indexname = 'notification_recipients_recipient_id_event_id_idx'`,
	).Scan(&indexdef)

	// Assert
	if err != nil {
		t.Fatalf("query pg_indexes: %v", err)
	}
	if !strings.Contains(indexdef, "(recipient_id, notification_event_id)") {
		t.Fatalf("indexdef = %q, want it to cover (recipient_id, notification_event_id)", indexdef)
	}
}

func TestNotificationReadsPrimaryKeyAlreadyCoversRecipientFirstLookup(t *testing.T) {
	// Arrange: notification_reads' primary key is already (recipient_id,
	// notification_event_id) - the exact order design doc 5章 asks an index
	// for - so no separate index led by recipient_id should be created. Other
	// lookups may have their own index (migration 000005 adds one led by
	// notification_event_id for the Project deletion cascade), so this counts
	// only the indexes led by recipient_id.
	pool := dbtest.NewPostgres(t)

	// Act
	var count int
	err := pool.QueryRow(context.Background(), `
		SELECT count(*)
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = i.indkey[0]
		WHERE c.relname = 'notification_reads' AND a.attname = 'recipient_id'`,
	).Scan(&count)

	// Assert
	if err != nil {
		t.Fatalf("query pg_index: %v", err)
	}
	if count != 1 {
		t.Fatalf("notification_reads has %d indexes led by recipient_id, want exactly 1 (the primary key's)", count)
	}
}

func TestMigrateIsIdempotentAgainstAnAlreadyMigratedDatabase(t *testing.T) {
	// Arrange: dbtest.NewPostgres already ran Migrate once.
	pool := dbtest.NewPostgres(t)
	dsn := pool.Config().ConnString()

	// Act
	err := notification.Migrate(dsn)

	// Assert
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestMigrateRejectsADSNWithoutAScheme(t *testing.T) {
	// Act
	err := notification.Migrate("host=localhost dbname=notification")

	// Assert
	if err == nil {
		t.Fatal("expected an error for a DSN without a scheme")
	}
}

func TestMigrateReportsAnUnreachableDatabase(t *testing.T) {
	// Act: nothing listens on port 1.
	err := notification.Migrate("postgres://notification:notification@127.0.0.1:1/notification?sslmode=disable&connect_timeout=2")

	// Assert
	if err == nil {
		t.Fatal("expected an error for an unreachable database")
	}
}

func TestMigrateErrorsNeverEchoThePassword(t *testing.T) {
	// The DSN carries the password and the caller logs the error, so no failure
	// path may include it.
	tests := []struct {
		name string
		dsn  string
	}{
		{"no scheme", "user:pgs3cret@host/db"},
		{"unparsable url", "postgres://user:pgs3cret@host:notaport/db"},
		{"unreachable", "postgres://user:pgs3cret@127.0.0.1:1/db?sslmode=disable&connect_timeout=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			err := notification.Migrate(tt.dsn)

			// Assert
			if err == nil {
				t.Fatal("Migrate succeeded, want an error")
			}
			if strings.Contains(err.Error(), "pgs3cret") {
				t.Fatalf("error leaks the password: %v", err)
			}
		})
	}
}

func TestDestinationScopeAndProjectMustPair(t *testing.T) {
	// ADR-0135: a PROJECT destination belongs to exactly one Project, and a
	// PLATFORM destination to none.
	tests := []struct {
		name      string
		scope     string
		projectID any
	}{
		{"project destination without a project", "PROJECT", nil},
		{"platform destination with a project", "PLATFORM", "proj-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			pool := dbtest.NewPostgres(t)

			// Act
			_, err := pool.Exec(context.Background(), `
				INSERT INTO notification_destinations
					(id, scope, project_id, channel, name, webhook_ciphertext, webhook_nonce,
					 webhook_key_id, webhook_host, webhook_fingerprint, created_by)
				VALUES ('d1', $1, $2, 'SLACK', 'n', '\x01', '\x02', 'k1', 'hooks.slack.com', 'abcd', 'u')`,
				tt.scope, tt.projectID)

			// Assert
			if err == nil {
				t.Fatal("insert succeeded, want a check violation")
			}
			if got := sqlState(t, err); got != checkViolation {
				t.Fatalf("sqlstate = %s, want %s", got, checkViolation)
			}
		})
	}
}
