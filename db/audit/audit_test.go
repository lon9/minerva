package audit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	audit "github.com/lon9/minerva/db/audit"
	"github.com/lon9/minerva/db/audit/dbtest"
)

const uniqueViolation = "23505"
const checkViolation = "23514"

func sqlState(t *testing.T, err error) string {
	t.Helper()
	pgErr, ok := err.(*pgconn.PgError)
	if !ok {
		t.Fatalf("expected *pgconn.PgError, got %T: %v", err, err)
	}
	return pgErr.Code
}

func TestRetentionPolicyDefaultsToNinetyDaysWithoutArchive(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()

	// Act
	_, err := pool.Exec(ctx, `INSERT INTO audit_retention_policies (project_id) VALUES ('p1')`)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Assert
	var class string
	var archive bool
	if err := pool.QueryRow(ctx,
		`SELECT retention_class, archive_enabled FROM audit_retention_policies WHERE project_id = 'p1'`,
	).Scan(&class, &archive); err != nil {
		t.Fatalf("select: %v", err)
	}
	if class != "90d" || archive {
		t.Fatalf("got (%q, %v), want (\"90d\", false)", class, archive)
	}
}

func TestRetentionPolicyRejectsUnknownRetentionClass(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act
	_, err := pool.Exec(context.Background(),
		`INSERT INTO audit_retention_policies (project_id, retention_class) VALUES ('p1', '7d')`)

	// Assert
	if err == nil {
		t.Fatal("expected check violation for retention_class '7d'")
	}
	if got := sqlState(t, err); got != checkViolation {
		t.Fatalf("sqlstate = %s, want %s", got, checkViolation)
	}
}

func TestRetentionPolicyIsUniquePerProject(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO audit_retention_policies (project_id) VALUES ('p1')`); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// Act
	_, err := pool.Exec(ctx, `INSERT INTO audit_retention_policies (project_id) VALUES ('p1')`)

	// Assert
	if err == nil {
		t.Fatal("expected unique violation")
	}
	if got := sqlState(t, err); got != uniqueViolation {
		t.Fatalf("sqlstate = %s, want %s", got, uniqueViolation)
	}
}

func TestArchiveRunsRejectUnknownStatus(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act
	_, err := pool.Exec(context.Background(),
		`INSERT INTO audit_archive_runs (id, project_id, bucket, watermark, status) VALUES ('r1', 'p1', 'b', now(), 'bogus')`)

	// Assert
	if err == nil {
		t.Fatal("expected check violation for status 'bogus'")
	}
	if got := sqlState(t, err); got != checkViolation {
		t.Fatalf("sqlstate = %s, want %s", got, checkViolation)
	}
}

func TestArchiveRunsAcceptEveryDocumentedStatus(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()

	for _, status := range []string{"running", "succeeded", "failed"} {
		// Act
		_, err := pool.Exec(ctx,
			`INSERT INTO audit_archive_runs (id, project_id, bucket, watermark, status, manifest_sha256, key_id) VALUES ($1, 'p1', 'b', now(), $1, 'hash', 'key-1')`, status)

		// Assert
		if err != nil {
			t.Errorf("status %q rejected: %v", status, err)
		}
	}
}

func TestArchiveRunsRejectASucceededRunWithoutAKeyID(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act: the next run compares the signer's key id to this one to decide whether to publish a new public key.
	_, err := pool.Exec(context.Background(),
		`INSERT INTO audit_archive_runs (id, project_id, bucket, watermark, status, manifest_sha256) VALUES ('r1', 'p1', 'b', now(), 'succeeded', 'hash')`)

	// Assert
	if err == nil {
		t.Fatal("expected check violation for a succeeded run without key_id")
	}
	if got := sqlState(t, err); got != checkViolation {
		t.Fatalf("sqlstate = %s, want %s", got, checkViolation)
	}
}

func TestArchiveRunsRejectASucceededRunWithoutAManifestHash(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act: a succeeded run with no manifest hash would break the chain's next link.
	_, err := pool.Exec(context.Background(),
		`INSERT INTO audit_archive_runs (id, project_id, bucket, watermark, status) VALUES ('r1', 'p1', 'b', now(), 'succeeded')`)

	// Assert
	if err == nil {
		t.Fatal("expected check violation for a succeeded run without manifest_sha256")
	}
	if got := sqlState(t, err); got != checkViolation {
		t.Fatalf("sqlstate = %s, want %s", got, checkViolation)
	}
}

func TestClickHouseSchemaMigrationsHoldOneRowPerVersion(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO audit_clickhouse_schema_migrations (version) VALUES (1)`); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// Act
	_, err := pool.Exec(ctx, `INSERT INTO audit_clickhouse_schema_migrations (version) VALUES (1)`)

	// Assert
	if err == nil {
		t.Fatal("expected unique violation for a repeated version")
	}
	if got := sqlState(t, err); got != uniqueViolation {
		t.Fatalf("sqlstate = %s, want %s", got, uniqueViolation)
	}
}

func TestClickHouseSchemaMigrationsHaveNoDirtyColumn(t *testing.T) {
	// Arrange
	pool := dbtest.NewPostgres(t)

	// Act: audit-log-design.md 7章 — the applier records only after success,
	// so a "dirty" state must not be representable.
	var n int
	err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'audit_clickhouse_schema_migrations' AND column_name = 'dirty'`).Scan(&n)

	// Assert
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if n != 0 {
		t.Fatal("audit_clickhouse_schema_migrations must not have a dirty column")
	}
}

func TestMigrateIsIdempotentAgainstAnAlreadyMigratedDatabase(t *testing.T) {
	// Arrange: dbtest.NewPostgres already ran Migrate once.
	pool := dbtest.NewPostgres(t)
	dsn := pool.Config().ConnString()

	// Act
	err := audit.Migrate(dsn)

	// Assert
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestMigrateRejectsADSNWithoutAScheme(t *testing.T) {
	// Act
	err := audit.Migrate("host=localhost dbname=audit")

	// Assert
	if err == nil {
		t.Fatal("expected an error for a DSN without a scheme")
	}
}

func TestMigrateReportsAnUnreachableDatabase(t *testing.T) {
	// Act: nothing listens on port 1.
	err := audit.Migrate("postgres://audit:audit@127.0.0.1:1/audit?sslmode=disable&connect_timeout=2")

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
			err := audit.Migrate(tt.dsn)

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
