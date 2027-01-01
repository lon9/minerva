package audit

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
)

// These scenarios run the pruner over the real ClickHouse (the runtime user
// reads, the pruning user lists and drops), the real Postgres policy and run
// stores, and real partitions. Each scenario uses its own old month in class 30d,
// so partitions are long expired and only the archive condition decides.

func realPruner(s *stack) *Pruner {
	return NewPruner(
		auditchrepo.NewPartitionRepository(s.conn, s.prune),
		auditrepo.NewRetentionPolicyRepository(s.pool),
		auditrepo.NewArchiveRunRepository(s.pool),
		PrunerConfig{},
	)
}

// oldEvent is an event in the 30d partition of the given month of 2020.
func oldEvent(projectID string, n int, month time.Month) auditchrepo.Event {
	return auditchrepo.Event{
		ID: eventID(n), ProjectID: projectID, OccurredAt: time.Date(2020, month, 10, 12, 0, 0, 0, time.UTC),
		RetentionClass: "30d",
	}
}

// seedOld writes events with a 30d class, which seed() would overwrite to 90d.
func seedOld(t *testing.T, s *stack, token string, events ...auditchrepo.Event) {
	t.Helper()
	for i := range events {
		events[i].ActorType, events[i].ActorID = "user", "user-1"
		events[i].Action, events[i].ResourceType, events[i].ResourceID = "iam.rolebindings.create", "role_binding", "rb-1"
		events[i].Outcome, events[i].SourceService, events[i].Metadata = "success", "iam-admin", "{}"
	}
	if err := s.repo.BatchInsert(context.Background(), events, token); err != nil {
		t.Fatalf("seed %s: %v", token, err)
	}
}

func enableArchive(t *testing.T, s *stack, projectID string) {
	t.Helper()
	if _, err := upsertPolicy(context.Background(), s.policies, auditrepo.RetentionPolicy{
		ProjectID: projectID, RetentionClass: "30d", ArchiveEnabled: true, ArchiveBucket: "bucket",
	}); err != nil {
		t.Fatalf("enable archive for %s: %v", projectID, err)
	}
}

// succeedRunAt records a succeeded archive run with the given watermark.
func succeedRunAt(t *testing.T, s *stack, projectID string, watermark time.Time) {
	t.Helper()
	runs := auditrepo.NewArchiveRunRepository(s.pool)
	run, err := runs.Begin(context.Background(), projectID, "bucket", watermark)
	if err != nil {
		t.Fatalf("begin run for %s: %v", projectID, err)
	}
	if err := runs.Succeed(context.Background(), run.ID, "manifest-hash", "key-1"); err != nil {
		t.Fatalf("succeed run for %s: %v", projectID, err)
	}
}

func TestPruneAgainstRealStores(t *testing.T) {
	s := newStack(t)
	scenarios := map[string]func(*testing.T, *stack){
		"drops an expired partition of projects that do not archive": testPruneDropsPartitionsOfNonArchivingProjects,
		"holds a partition until the archive watermark passes":       testPruneHoldsUntilTheWatermarkPasses,
		"a stalled project holds only the partitions it has data in": testPruneStalledProjectHoldsOnlyItsPartitions,
		"never drops a partition that has not expired":               testPruneKeepsUnexpiredPartitions,
	}
	for name, run := range scenarios {
		t.Run(name, func(t *testing.T) { run(t, s) })
	}
}

func testPruneDropsPartitionsOfNonArchivingProjects(t *testing.T, s *stack) {
	// Arrange
	const project = "it-prune-plain"
	seedOld(t, s, "plain-1", oldEvent(project, 1, time.January))

	// Act
	res, err := realPruner(s).Prune(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if n := countRows(t, s, project); n != 0 {
		t.Fatalf("rows left = %d, want the expired partition dropped; result = %+v", n, res)
	}
}

func testPruneHoldsUntilTheWatermarkPasses(t *testing.T, s *stack) {
	// Arrange: the archive is on and has exported only up to an hour ago.
	const project = "it-prune-hold"
	enableArchive(t, s, project)
	seedOld(t, s, "hold-1", oldEvent(project, 2, time.February))
	succeedRunAt(t, s, project, time.Now().Add(-time.Hour))

	// Act
	res, err := realPruner(s).Prune(context.Background())

	// Assert: the row was recorded after the watermark, so it is not exported yet.
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if n := countRows(t, s, project); n != 1 {
		t.Fatalf("rows = %d, want the partition held with its row intact", n)
	}
	held := false
	for _, h := range res.Held {
		if h.ProjectID == project {
			held = true
		}
	}
	if !held {
		t.Fatalf("held = %+v, want the project reported as holding its partition", res.Held)
	}

	// Act again: the archive catches up past the row.
	succeedRunAt(t, s, project, time.Now().Add(time.Minute))
	if _, err := realPruner(s).Prune(context.Background()); err != nil {
		t.Fatalf("Prune after catching up: %v", err)
	}

	// Assert
	if n := countRows(t, s, project); n != 0 {
		t.Fatalf("rows = %d, want the partition dropped once exported", n)
	}
}

func testPruneStalledProjectHoldsOnlyItsPartitions(t *testing.T, s *stack) {
	// Arrange: the stalled project has data only in March; the other only in April.
	const stalled, other = "it-prune-stalled", "it-prune-other"
	enableArchive(t, s, stalled)
	seedOld(t, s, "stalled-1", oldEvent(stalled, 3, time.March))
	seedOld(t, s, "other-1", oldEvent(other, 4, time.April))

	// Act
	if _, err := realPruner(s).Prune(context.Background()); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	// Assert
	if n := countRows(t, s, stalled); n != 1 {
		t.Fatalf("stalled project rows = %d, want its partition held (archive enabled, never run)", n)
	}
	if n := countRows(t, s, other); n != 0 {
		t.Fatalf("other project rows = %d, want its own partition dropped regardless of the stalled one", n)
	}
}

func testPruneKeepsUnexpiredPartitions(t *testing.T, s *stack) {
	// Arrange
	const project = "it-prune-fresh"
	e := oldEvent(project, 5, time.January)
	e.OccurredAt = time.Now().UTC()
	seedOld(t, s, "fresh-1", e)

	// Act
	res, err := realPruner(s).Prune(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if n := countRows(t, s, project); n != 1 {
		t.Fatalf("rows = %d, want a current-month partition left alone; result = %+v", n, res)
	}
}
