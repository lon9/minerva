package auditch

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5/pgxpool"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
)

// clickHouseAccessDenied is ClickHouse's ACCESS_DENIED error code.
const clickHouseAccessDenied = 497

// migratedClickHouse starts ClickHouse + Postgres and runs the embedded
// migrations as the migration user, exactly as `audit-admin migrate` will.
func migratedClickHouse(t *testing.T) (*chdbtest.Server, *pgxpool.Pool) {
	t.Helper()
	srv := chdbtest.NewClickHouse(t)
	pool := auditdbtest.NewPostgres(t)
	migrate := srv.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword)
	if err := Apply(context.Background(), migrate, pool); err != nil {
		t.Fatalf("apply embedded migrations: %v", err)
	}
	return srv, pool
}

// insertEvent writes one event as the given connection's user.
func insertEvent(ctx context.Context, conn driver.Conn, id string, occurredAt time.Time) error {
	return conn.Exec(ctx, `
		INSERT INTO audit.audit_events
		  (id, project_id, occurred_at, actor_type, actor_id, action, resource_type,
		   resource_id, outcome, retention_class, source_service, trace_id, request_id, metadata)
		VALUES (?, 'p1', ?, 'user', 'u1', 'iam.rolebindings.create', 'role_binding',
		        'rb1', 'success', '90d', 'iam-admin', '', '', '{}')`, id, occurredAt)
}

func countEvents(t *testing.T, conn driver.Conn) uint64 {
	t.Helper()
	var n uint64
	if err := conn.QueryRow(context.Background(), `SELECT count() FROM audit.audit_events`).Scan(&n); err != nil {
		t.Fatalf("count events: %v", err)
	}
	return n
}

func assertAccessDenied(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("statement succeeded, want ACCESS_DENIED")
	}
	var ex *clickhouse.Exception
	if !errors.As(err, &ex) || ex.Code != clickHouseAccessDenied {
		t.Fatalf("err = %v, want ClickHouse ACCESS_DENIED (%d)", err, clickHouseAccessDenied)
	}
}

// A fixed, well-inside-the-window event time; its partition is ('90d', 202609).
var eventTime = time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)

const eventPartition = "('90d', 202609)"

func TestApplyCreatesTheReplicatedPartitionedAppendOnlyAuditEventsTable(t *testing.T) {
	// Arrange
	srv, pool := migratedClickHouse(t)
	admin := srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)

	// Act
	var engine, partitionKey, sortingKey string
	err := admin.QueryRow(context.Background(), `
		SELECT engine, partition_key, sorting_key FROM system.tables
		WHERE database = 'audit' AND name = 'audit_events'`).Scan(&engine, &partitionKey, &sortingKey)

	// Assert
	if err != nil {
		t.Fatalf("describe audit_events: %v", err)
	}
	if engine != "ReplicatedReplacingMergeTree" {
		t.Errorf("engine = %q, want ReplicatedReplacingMergeTree", engine)
	}
	if want := "(retention_class, toYYYYMM(occurred_at))"; partitionKey != want {
		t.Errorf("partition key = %q, want %q", partitionKey, want)
	}
	if want := "project_id, occurred_at, id"; sortingKey != want {
		t.Errorf("sorting key = %q, want %q", sortingKey, want)
	}
	if got, want := recordedVersions(t, pool), []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("recorded versions %v, want %v", got, want)
	}
}

func TestApplyAgainstRealClickHouseIsIdempotentAndRecoversFromLostRecords(t *testing.T) {
	// Arrange: everything applied, then the Postgres records are lost — the
	// state a crash between the ClickHouse DDL and its recording would leave.
	srv, pool := migratedClickHouse(t)
	migrate := srv.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `TRUNCATE audit_clickhouse_schema_migrations`); err != nil {
		t.Fatalf("simulate lost records: %v", err)
	}

	// Act: re-running the same (IF NOT EXISTS, ON CLUSTER) DDL must succeed.
	err := Apply(ctx, migrate, pool)

	// Assert
	if err != nil {
		t.Fatalf("re-apply against existing schema: %v", err)
	}
	if got, want := recordedVersions(t, pool), []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("recorded versions %v, want %v", got, want)
	}
}

func TestRuntimeUserCanInsertAndSelectEvents(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)

	// Act
	err := insertEvent(context.Background(), runtime, "01J0000000000000000000AAAA", eventTime)

	// Assert
	if err != nil {
		t.Fatalf("insert as runtime user: %v", err)
	}
	if n := countEvents(t, runtime); n != 1 {
		t.Fatalf("runtime user sees %d events, want 1", n)
	}
}

func TestRuntimeUserCannotRewriteOrRemoveEventsOrChangeSchema(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	ctx := context.Background()
	if err := insertEvent(ctx, runtime, "01J0000000000000000000AAAA", eventTime); err != nil {
		t.Fatalf("seed: %v", err)
	}

	statements := map[string]string{
		"ALTER UPDATE":       `ALTER TABLE audit.audit_events UPDATE actor_id = 'x' WHERE 1`,
		"ALTER DELETE":       `ALTER TABLE audit.audit_events DELETE WHERE 1`,
		"lightweight DELETE": `DELETE FROM audit.audit_events WHERE 1`,
		"DROP PARTITION":     `ALTER TABLE audit.audit_events DROP PARTITION ` + eventPartition,
		"TRUNCATE":           `TRUNCATE TABLE audit.audit_events`,
		"DROP TABLE":         `DROP TABLE audit.audit_events`,
		"CREATE TABLE":       `CREATE TABLE audit.other (x UInt8) ENGINE = Memory`,
		"ALTER ADD COLUMN":   `ALTER TABLE audit.audit_events ADD COLUMN extra String`,
	}
	for name, stmt := range statements {
		t.Run(name, func(t *testing.T) {
			// Act
			err := runtime.Exec(ctx, stmt)

			// Assert
			assertAccessDenied(t, err)
		})
	}
	if n := countEvents(t, runtime); n != 1 {
		t.Fatalf("event count = %d after the denied statements, want 1", n)
	}
}

func TestPruneUserCanDropAnExpiredPartition(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	prune := srv.Conn(t, chdbtest.PruneUser, chdbtest.PrunePassword)
	admin := srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	ctx := context.Background()
	if err := insertEvent(ctx, runtime, "01J0000000000000000000AAAA", eventTime); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Act
	err := prune.Exec(ctx, `ALTER TABLE audit.audit_events DROP PARTITION `+eventPartition)

	// Assert
	if err != nil {
		t.Fatalf("drop partition as prune user: %v", err)
	}
	if n := countEvents(t, admin); n != 0 {
		t.Fatalf("event count = %d after dropping the partition, want 0", n)
	}
}

// Everything the pruning user must not do AND that ClickHouse's privilege
// model can actually deny. Row-level ALTER DELETE — and, as of ClickHouse
// 26.9, lightweight DELETE too — cannot be denied; both are pinned
// separately below as known gaps.
func TestPruneUserCannotUpdateInsertTruncateOrReadEvents(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	prune := srv.Conn(t, chdbtest.PruneUser, chdbtest.PrunePassword)
	ctx := context.Background()
	if err := insertEvent(ctx, runtime, "01J0000000000000000000AAAA", eventTime); err != nil {
		t.Fatalf("seed: %v", err)
	}

	statements := map[string]string{
		"ALTER UPDATE": `ALTER TABLE audit.audit_events UPDATE actor_id = 'x' WHERE 1`,
		"TRUNCATE":     `TRUNCATE TABLE audit.audit_events`,
		"DROP TABLE":   `DROP TABLE audit.audit_events`,
		"INSERT": `INSERT INTO audit.audit_events (id, project_id, occurred_at, retention_class)
		           VALUES ('01J0000000000000000000BBBB', 'p1', now(), '90d')`,
	}
	for name, stmt := range statements {
		t.Run(name, func(t *testing.T) {
			// Act
			err := prune.Exec(ctx, stmt)

			// Assert
			assertAccessDenied(t, err)
		})
	}
	t.Run("SELECT", func(t *testing.T) {
		// Act
		var n uint64
		err := prune.QueryRow(ctx, `SELECT count() FROM audit.audit_events`).Scan(&n)

		// Assert
		assertAccessDenied(t, err)
	})
}

// KNOWN GAP (ADR-0044「実装着手前の検証項目」: GRANTの粒度; recorded in
// audit-log-implementation-todo.md 既知のギャップ). ClickHouse has no privilege
// finer than ALTER DELETE for ALTER ... DROP PARTITION, so the pruning
// credential — the only one allowed to drop partitions — can also delete
// individual rows by mutation. audit-log-design.md 4.4節 states the pruning
// user has "ALTER DROP PARTITION のみ"; that cannot be expressed as a GRANT.
//
// This pins the actual behaviour so the gap stays visible: if ClickHouse ever
// gains a narrower privilege and this test starts failing, tighten
// deploy/dev/compose/clickhouse/users.d/audit_users.xml and turn this into a denial test.
func TestKnownGapPruneUserCanDeleteIndividualRowsBecauseDropPartitionNeedsAlterDelete(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	prune := srv.Conn(t, chdbtest.PruneUser, chdbtest.PrunePassword)
	admin := srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	ctx := context.Background()
	if err := insertEvent(ctx, runtime, "01J0000000000000000000AAAA", eventTime); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Act: a row-level mutation, not a partition drop. mutations_sync=1 waits
	// for it to actually apply, so an accepted-but-inert statement can't pass.
	err := prune.Exec(ctx, `ALTER TABLE audit.audit_events DELETE WHERE project_id = 'p1' SETTINGS mutations_sync = 1`)

	// Assert
	if err != nil {
		t.Fatalf("expected the known gap (ALTER DELETE permitted), got: %v", err)
	}
	if n := countEvents(t, admin); n != 0 {
		t.Fatalf("event count = %d, want 0: the mutation was accepted but did not delete", n)
	}
}

// KNOWN GAP, observed after bumping the image to clickhouse/clickhouse-server:
// 26.9 (2026-09-22). ADR-0044's verification against 25.8 found the pruning
// user's lightweight DELETE denied with ACCESS_DENIED even though it already
// held ALTER DELETE; 26.9 accepts it. This does not widen what the pruning
// user can reach — lightweight DELETE removes the same rows the ALTER DELETE
// known gap above already lets it remove — it only adds a second SQL syntax
// for the same privilege. Pinned here for the same reason as the test above:
// if ClickHouse denies this again, move it back into
// TestPruneUserCannotUpdateInsertTruncateOrReadEvents.
func TestKnownGapPruneUserCanLightweightDeleteIndividualRows(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	prune := srv.Conn(t, chdbtest.PruneUser, chdbtest.PrunePassword)
	admin := srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	ctx := context.Background()
	if err := insertEvent(ctx, runtime, "01J0000000000000000000AAAA", eventTime); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Act
	err := prune.Exec(ctx, `DELETE FROM audit.audit_events WHERE project_id = 'p1'`)

	// Assert
	if err != nil {
		t.Fatalf("expected the known gap (lightweight DELETE permitted), got: %v", err)
	}
	if n := countEvents(t, admin); n != 0 {
		t.Fatalf("event count = %d, want 0: the lightweight DELETE was accepted but did not delete", n)
	}
}

func TestMigrateUserCannotReadWriteOrRemoveEvents(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	migrate := srv.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword)
	ctx := context.Background()
	if err := insertEvent(ctx, runtime, "01J0000000000000000000AAAA", eventTime); err != nil {
		t.Fatalf("seed: %v", err)
	}

	statements := map[string]string{
		"ALTER DELETE":   `ALTER TABLE audit.audit_events DELETE WHERE 1`,
		"DROP PARTITION": `ALTER TABLE audit.audit_events DROP PARTITION ` + eventPartition,
		"TRUNCATE":       `TRUNCATE TABLE audit.audit_events`,
		"DROP TABLE":     `DROP TABLE audit.audit_events`,
		"INSERT": `INSERT INTO audit.audit_events (id, project_id, occurred_at, retention_class)
		           VALUES ('01J0000000000000000000BBBB', 'p1', now(), '90d')`,
	}
	for name, stmt := range statements {
		t.Run(name, func(t *testing.T) {
			// Act
			err := migrate.Exec(ctx, stmt)

			// Assert
			assertAccessDenied(t, err)
		})
	}
}
