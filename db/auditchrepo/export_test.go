package auditchrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
)

// recordedAt reads the writer-acceptance time ClickHouse assigned to an event.
func recordedAt(t *testing.T, f *fixture, projectID, id string) time.Time {
	t.Helper()
	e, err := f.repo.Get(context.Background(), projectID, id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return e.RecordedAt
}

func TestListForExport_ReturnsOnlyTheHalfOpenRecordedAtRange(t *testing.T) {
	// Arrange: three events accepted at clearly separated times.
	f := newFixture(t)
	p := project(t)
	insert(t, f, "t1", newEvent(p, 1, baseTime))
	time.Sleep(20 * time.Millisecond)
	insert(t, f, "t2", newEvent(p, 2, baseTime))
	time.Sleep(20 * time.Millisecond)
	insert(t, f, "t3", newEvent(p, 3, baseTime))
	r1, r2 := recordedAt(t, f, p, eventID(1)), recordedAt(t, f, p, eventID(2))

	// Act: (r1, r2] must hold event 2 only - the lower bound is exclusive (the
	// previous run's watermark), the upper bound inclusive.
	page, err := f.repo.ListForExport(context.Background(), auditchrepo.ExportFilter{
		ProjectID: p, After: r1, Through: r2,
	})

	// Assert
	if err != nil {
		t.Fatalf("ListForExport: %v", err)
	}
	if got := ids(page.Events); len(got) != 1 || got[0] != eventID(2) {
		t.Fatalf("ids = %v, want [%s]", got, eventID(2))
	}
	if page.Next != nil {
		t.Fatalf("Next = %+v, want nil on the last page", page.Next)
	}
}

func TestListForExport_OrdersOldestRecordedFirstAndPaginatesWithoutGapsOrRepeats(t *testing.T) {
	// Arrange: five events inserted one by one, so recorded_at strictly grows.
	f := newFixture(t)
	p := project(t)
	for i := 1; i <= 5; i++ {
		insert(t, f, "t"+eventID(i), newEvent(p, i, baseTime))
		time.Sleep(5 * time.Millisecond)
	}
	through := recordedAt(t, f, p, eventID(5))

	// Act: walk the range two events at a time.
	var got []string
	var cursor *auditchrepo.ExportCursor
	for pages := range 10 {
		page, err := f.repo.ListForExport(context.Background(), auditchrepo.ExportFilter{
			ProjectID: p, Through: through, Cursor: cursor, PageSize: 2,
		})
		if err != nil {
			t.Fatalf("ListForExport page %d: %v", pages, err)
		}
		got = append(got, ids(page.Events)...)
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}

	// Assert
	want := []string{eventID(1), eventID(2), eventID(3), eventID(4), eventID(5)}
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

func TestListForExport_ScopesToTheProject(t *testing.T) {
	// Arrange
	f := newFixture(t)
	p := project(t)
	insert(t, f, "mine", newEvent(p, 1, baseTime))
	insert(t, f, "theirs", newEvent(p+"-other", 2, baseTime))

	// Act
	page, err := f.repo.ListForExport(context.Background(), auditchrepo.ExportFilter{
		ProjectID: p, Through: time.Now().Add(time.Minute),
	})

	// Assert
	if err != nil {
		t.Fatalf("ListForExport: %v", err)
	}
	if got := ids(page.Events); len(got) != 1 || got[0] != eventID(1) {
		t.Fatalf("ids = %v, want only %s", got, eventID(1))
	}
}

func TestListForExport_CollapsesPhysicalDuplicatesOfOneEventID(t *testing.T) {
	// Arrange: the same event resent under a different dedup token lands twice.
	f := newFixture(t)
	p := project(t)
	insert(t, f, "first", newEvent(p, 1, baseTime))
	insert(t, f, "resend", newEvent(p, 1, baseTime))

	// Act
	page, err := f.repo.ListForExport(context.Background(), auditchrepo.ExportFilter{
		ProjectID: p, Through: time.Now().Add(time.Minute),
	})

	// Assert
	if err != nil {
		t.Fatalf("ListForExport: %v", err)
	}
	if len(page.Events) != 1 {
		t.Fatalf("got %d events, want 1 (duplicates collapsed)", len(page.Events))
	}
}

func TestListForExport_RequiresProjectAndUpperBound(t *testing.T) {
	// Arrange
	f := newFixture(t)

	// Act / Assert
	if _, err := f.repo.ListForExport(context.Background(), auditchrepo.ExportFilter{Through: time.Now()}); !errors.Is(err, auditchrepo.ErrProjectIDRequired) {
		t.Fatalf("missing project: err = %v, want ErrProjectIDRequired", err)
	}
	if _, err := f.repo.ListForExport(context.Background(), auditchrepo.ExportFilter{ProjectID: "p"}); !errors.Is(err, auditchrepo.ErrExportRangeRequired) {
		t.Fatalf("missing upper bound: err = %v, want ErrExportRangeRequired", err)
	}
}
