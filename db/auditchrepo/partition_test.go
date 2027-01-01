package auditchrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/db/auditchrepo"
)

// partitionFixture adds the pruning user's connection, which can drop a
// partition but not read anything, next to the runtime user's read-only one.
type partitionFixture struct {
	*fixture
	pruner driver.Conn
	repo   *auditchrepo.PartitionRepository
}

func newPartitionFixture(t *testing.T) *partitionFixture {
	t.Helper()
	f := newFixture(t)
	prune := f.srv.Conn(t, chdbtest.PruneUser, chdbtest.PrunePassword)
	return &partitionFixture{fixture: f, pruner: prune, repo: auditchrepo.NewPartitionRepository(f.runtime, prune)}
}

// at returns a time inside the given month, so events land in a chosen partition.
func at(year int, month time.Month) time.Time {
	return time.Date(year, month, 15, 12, 0, 0, 0, time.UTC)
}

// newClassEvent is newEvent in a given retention class.
func newClassEvent(projectID string, n int, occurredAt time.Time, class string) auditchrepo.Event {
	e := newEvent(projectID, n, occurredAt)
	e.RetentionClass = class
	return e
}

func TestPartitionRepository_ListsEveryActivePartitionOnceAsClassAndMonth(t *testing.T) {
	// Arrange
	f := newPartitionFixture(t)
	p := project(t)
	insert(t, f.fixture, "p1", newClassEvent(p, 1, at(2026, time.June), "90d"), newClassEvent(p, 2, at(2026, time.June), "90d"))
	insert(t, f.fixture, "p2", newClassEvent(p, 3, at(2026, time.July), "90d"))
	insert(t, f.fixture, "p3", newClassEvent(p, 4, at(2026, time.June), "365d"))

	// Act
	got, err := f.repo.Partitions(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Partitions: %v", err)
	}
	want := map[auditchrepo.Partition]bool{
		{RetentionClass: "90d", Month: 202606}:  true,
		{RetentionClass: "90d", Month: 202607}:  true,
		{RetentionClass: "365d", Month: 202606}: true,
	}
	seen := map[auditchrepo.Partition]int{}
	for _, part := range got {
		seen[part]++
	}
	for part := range want {
		if seen[part] != 1 {
			t.Errorf("partition %+v listed %d times, want once; got %v", part, seen[part], got)
		}
	}
}

func TestPartitionRepository_ProjectExtentsReportEachProjectsNewestRecordedAt(t *testing.T) {
	// Arrange: two projects share one partition; a different partition holds a third.
	f := newPartitionFixture(t)
	a, b := project(t)+"-a", project(t)+"-b"
	insert(t, f.fixture, "a1", newClassEvent(a, 1, at(2026, time.June), "90d"))
	time.Sleep(20 * time.Millisecond)
	insert(t, f.fixture, "b1", newClassEvent(b, 2, at(2026, time.June), "90d"))
	time.Sleep(20 * time.Millisecond)
	insert(t, f.fixture, "a2", newClassEvent(a, 3, at(2026, time.June), "90d"))
	insert(t, f.fixture, "elsewhere", newClassEvent(project(t)+"-other", 4, at(2026, time.July), "90d"))
	newestA := recordedAt(t, f.fixture, a, eventID(3))
	newestB := recordedAt(t, f.fixture, b, eventID(2))

	// Act
	got, err := f.repo.ProjectExtents(context.Background(), auditchrepo.Partition{RetentionClass: "90d", Month: 202606})

	// Assert
	if err != nil {
		t.Fatalf("ProjectExtents: %v", err)
	}
	extents := map[string]time.Time{}
	for _, e := range got {
		extents[e.ProjectID] = e.MaxRecordedAt
	}
	if len(extents) < 2 || !extents[a].Equal(newestA) || !extents[b].Equal(newestB) {
		t.Fatalf("extents = %v, want %s at %v and %s at %v", extents, a, newestA, b, newestB)
	}
	if _, leaked := extents[project(t)+"-other"]; leaked {
		t.Fatal("a project that only has rows in another partition leaked into this one")
	}
}

func TestPartitionRepository_DropPartitionRemovesOnlyThatPartition(t *testing.T) {
	// Arrange
	f := newPartitionFixture(t)
	p := project(t)
	insert(t, f.fixture, "old", newClassEvent(p, 1, at(2026, time.June), "90d"))
	insert(t, f.fixture, "other-month", newClassEvent(p, 2, at(2026, time.July), "90d"))
	insert(t, f.fixture, "other-class", newClassEvent(p, 3, at(2026, time.June), "365d"))

	// Act
	err := f.repo.DropPartition(context.Background(), auditchrepo.Partition{RetentionClass: "90d", Month: 202606})

	// Assert
	if err != nil {
		t.Fatalf("DropPartition: %v", err)
	}
	if n := physicalRows(t, f.runtime, p); n != 2 {
		t.Fatalf("rows left = %d, want 2 (only the dropped partition's row gone)", n)
	}
	if _, err := f.fixture.repo.Get(context.Background(), p, eventID(1)); !errors.Is(err, auditchrepo.ErrNotFound) {
		t.Fatalf("Get of the dropped partition's event = %v, want ErrNotFound", err)
	}
}

func TestPartitionRepository_DropPartitionRefusesAMalformedPartition(t *testing.T) {
	// Arrange: the partition is spliced into SQL text, so it must be a plain class and a yyyymm.
	f := newPartitionFixture(t)
	p := project(t)
	insert(t, f.fixture, "keep", newClassEvent(p, 1, at(2026, time.June), "90d"))
	bad := []auditchrepo.Partition{
		{RetentionClass: "", Month: 202606},
		{RetentionClass: "90d'); DROP TABLE audit.audit_events; --", Month: 202606},
		{RetentionClass: "90 d", Month: 202606},
		{RetentionClass: "90d", Month: 0},
		{RetentionClass: "90d", Month: 20260},
		{RetentionClass: "90d", Month: 202613},
	}

	for _, part := range bad {
		// Act
		err := f.repo.DropPartition(context.Background(), part)

		// Assert
		if !errors.Is(err, auditchrepo.ErrInvalidPartition) {
			t.Errorf("DropPartition(%+v) = %v, want ErrInvalidPartition", part, err)
		}
	}
	if n := physicalRows(t, f.runtime, p); n != 1 {
		t.Fatalf("rows = %d, want the event untouched", n)
	}
}

func TestPartitionRepository_TheReadSideCannotDropAndThePruneSideCannotRead(t *testing.T) {
	// Arrange: the two connections must not be swappable.
	f := newPartitionFixture(t)
	p := project(t)
	insert(t, f.fixture, "keep", newClassEvent(p, 1, at(2026, time.June), "90d"))

	// Act
	swapped := auditchrepo.NewPartitionRepository(f.pruner, f.runtime)
	_, readErr := swapped.ProjectExtents(context.Background(), auditchrepo.Partition{RetentionClass: "90d", Month: 202606})
	_, listErr := swapped.Partitions(context.Background())
	dropErr := swapped.DropPartition(context.Background(), auditchrepo.Partition{RetentionClass: "90d", Month: 202606})

	// Assert
	if readErr == nil {
		t.Error("the prune user read events, which it must not be able to")
	}
	if listErr == nil {
		t.Error("the runtime user listed system.parts, which only the pruning user is granted")
	}
	if dropErr == nil {
		t.Error("the runtime user dropped a partition, which it must not be able to")
	}
	if n := physicalRows(t, f.runtime, p); n != 1 {
		t.Fatalf("rows = %d, want the event untouched by the runtime user", n)
	}
}
