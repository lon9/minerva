package auditch

// These tests pin the ClickHouse behaviours audit-log-design.md 6章/7章 and
// ADR-0044/ADR-0048 build on (「実装着手前の検証項目」). They run against the
// real single-node + Keeper topology shipped in deploy/dev/compose/clickhouse, so a
// ClickHouse upgrade that changes any of them fails here rather than in
// production.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
)

// clickHouseTooFewLiveReplicas is ClickHouse's TOO_FEW_LIVE_REPLICAS error
// code, returned when insert_quorum exceeds the number of live replicas.
const clickHouseTooFewLiveReplicas = 285

const insertEventSQL = `INSERT INTO audit.audit_events
	(id, project_id, occurred_at, actor_type, actor_id, action, resource_type,
	 resource_id, outcome, retention_class, source_service, trace_id, request_id, metadata)`

// eventID returns a 26-character ID (audit_events.id is FixedString(26)).
func eventID(suffix string) string {
	const pad = "00000000000000000000000000"
	return pad[len(suffix):] + suffix
}

// insertBatch writes the events as one native-protocol batch, the way the
// writer will, with the given ClickHouse settings applied to the insert.
func insertBatch(ctx context.Context, conn driver.Conn, settings clickhouse.Settings, occurredAt time.Time, ids ...string) error {
	batch, err := conn.PrepareBatch(clickhouse.Context(ctx, clickhouse.WithSettings(settings)), insertEventSQL)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := batch.Append(id, "p1", occurredAt, "user", "u1", "iam.rolebindings.create",
			"role_binding", "rb1", "success", "90d", "iam-admin", "", "", "{}"); err != nil {
			return err
		}
	}
	return batch.Send()
}

// countDistinctEventsByReadPath counts rows the way List dedups them:
// LIMIT 1 BY id (audit-log-design.md 5章).
func countDistinctEventsByReadPath(t *testing.T, conn driver.Conn) uint64 {
	t.Helper()
	var n uint64
	err := conn.QueryRow(context.Background(), `
		SELECT count() FROM (SELECT id FROM audit.audit_events
		                     WHERE project_id = 'p1' ORDER BY occurred_at, id LIMIT 1 BY id)`).Scan(&n)
	if err != nil {
		t.Fatalf("count via LIMIT 1 BY id: %v", err)
	}
	return n
}

func TestInsertDeduplicationTokenMakesARetriedBatchLandOnce(t *testing.T) {
	// Arrange
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	settings := clickhouse.Settings{"insert_deduplication_token": "batch-1"}
	ids := []string{eventID("A"), eventID("B")}

	// Act: the same batch is sent twice (a retry after a lost ack).
	first := insertBatch(context.Background(), runtime, settings, eventTime, ids...)
	second := insertBatch(context.Background(), runtime, settings, eventTime, ids...)

	// Assert
	if first != nil || second != nil {
		t.Fatalf("insert errors: first=%v second=%v", first, second)
	}
	if got := countEvents(t, runtime); got != 2 {
		t.Fatalf("rows = %d, want 2 (the retry must be dropped by block dedup)", got)
	}
}

func TestSameDedupTokenDropsADifferentBatchSoTheTokenMustDeriveFromTheEventIDs(t *testing.T) {
	// Arrange: ClickHouse trusts the token, not the block contents.
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	settings := clickhouse.Settings{"insert_deduplication_token": "reused-token"}

	// Act
	err1 := insertBatch(context.Background(), runtime, settings, eventTime, eventID("A"))
	err2 := insertBatch(context.Background(), runtime, settings, eventTime, eventID("B"))

	// Assert: event B is silently lost. A writer that reuses a token across
	// different batches would drop audit events without any error.
	if err1 != nil || err2 != nil {
		t.Fatalf("insert errors: %v %v", err1, err2)
	}
	if got := countEvents(t, runtime); got != 1 {
		t.Fatalf("rows = %d, want 1 (same token, different content: second batch dropped)", got)
	}
}

func TestDifferentTokensForTheSameEventAreDedupedByReadAndByMerge(t *testing.T) {
	// Arrange: a resend that lands in a different batch gets a different token
	// (ADR-0044 冪等性(b)(c)), so insert-time dedup does not catch it.
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	admin := srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	ctx := context.Background()
	if err := insertBatch(ctx, runtime, clickhouse.Settings{"insert_deduplication_token": "t1"}, eventTime, eventID("A")); err != nil {
		t.Fatal(err)
	}
	if err := insertBatch(ctx, runtime, clickhouse.Settings{"insert_deduplication_token": "t2"}, eventTime, eventID("A")); err != nil {
		t.Fatal(err)
	}

	// Act / Assert 1: both rows are physically present, but the read path hides the duplicate.
	if got := countEvents(t, runtime); got != 2 {
		t.Fatalf("rows before merge = %d, want 2", got)
	}
	if got := countDistinctEventsByReadPath(t, runtime); got != 1 {
		t.Fatalf("LIMIT 1 BY id rows = %d, want 1", got)
	}

	// Act / Assert 2: a merge collapses the physical duplicate.
	if err := admin.Exec(ctx, `OPTIMIZE TABLE audit.audit_events FINAL`); err != nil {
		t.Fatalf("optimize: %v", err)
	}
	if got := countEvents(t, runtime); got != 1 {
		t.Fatalf("rows after OPTIMIZE FINAL = %d, want 1", got)
	}
}

func TestReplacingMergeTreeOnlyCollapsesRowsWithTheWholeSortKeyEqualSoTheReadPathMustDedupOnID(t *testing.T) {
	// Arrange: the same event ID resent with a different occurred_at (same
	// partition) is NOT a duplicate to the merge, because occurred_at is part of
	// the sort key. This is why the writer must not rewrite occurred_at on a
	// resend and why List dedups on id alone.
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	admin := srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	ctx := context.Background()
	if err := insertBatch(ctx, runtime, clickhouse.Settings{}, eventTime, eventID("A")); err != nil {
		t.Fatal(err)
	}
	if err := insertBatch(ctx, runtime, clickhouse.Settings{}, eventTime.Add(time.Second), eventID("A")); err != nil {
		t.Fatal(err)
	}

	// Act
	if err := admin.Exec(ctx, `OPTIMIZE TABLE audit.audit_events FINAL`); err != nil {
		t.Fatalf("optimize: %v", err)
	}

	// Assert
	if got := countEvents(t, runtime); got != 2 {
		t.Fatalf("rows after OPTIMIZE FINAL = %d, want 2 (different sort key: not collapsed)", got)
	}
	if got := countDistinctEventsByReadPath(t, runtime); got != 1 {
		t.Fatalf("LIMIT 1 BY id rows = %d, want 1", got)
	}
}

func TestInsertQuorumOneSucceedsAndQuorumAboveTheReplicaCountFails(t *testing.T) {
	// Arrange: one replica.
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	ctx := context.Background()

	// Act
	quorumOne := insertBatch(ctx, runtime, clickhouse.Settings{"insert_quorum": 1}, eventTime, eventID("A"))
	quorumTwo := insertBatch(ctx, runtime, clickhouse.Settings{"insert_quorum": 2}, eventTime, eventID("B"))

	// Assert
	if quorumOne != nil {
		t.Fatalf("insert_quorum=1: %v, want success", quorumOne)
	}
	var ex *clickhouse.Exception
	if !errors.As(quorumTwo, &ex) || ex.Code != clickHouseTooFewLiveReplicas {
		t.Fatalf("insert_quorum=2 on one replica: err = %v, want TOO_FEW_LIVE_REPLICAS (%d)", quorumTwo, clickHouseTooFewLiveReplicas)
	}
	if got := countEvents(t, runtime); got != 1 {
		t.Fatalf("rows = %d, want 1 (the failed-quorum insert must not land)", got)
	}
}

func TestAsyncInsertWithWaitStillHonoursTheDedupToken(t *testing.T) {
	// Arrange: ADR-0048 検証項目「async_insertとdedup tokenの併用可否」.
	srv, _ := migratedClickHouse(t)
	runtime := srv.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	settings := clickhouse.Settings{
		"async_insert":               1,
		"wait_for_async_insert":      1,
		"async_insert_deduplicate":   1,
		"insert_deduplication_token": "async-1",
	}

	// Act
	first := insertBatch(context.Background(), runtime, settings, eventTime, eventID("A"))
	second := insertBatch(context.Background(), runtime, settings, eventTime, eventID("A"))

	// Assert
	if first != nil || second != nil {
		t.Fatalf("insert errors: %v %v", first, second)
	}
	if got := countEvents(t, runtime); got != 1 {
		t.Fatalf("rows = %d, want 1", got)
	}
}
