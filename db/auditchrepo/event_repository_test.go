package auditchrepo_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/db/auditchrepo"
)

func TestEventRepository_BatchInsertThenGetRoundTripsEveryField(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	want := newEvent(p, 1, baseTime)
	before := time.Now().UTC().Add(-time.Minute)

	// Act
	if err := f.repo.BatchInsert(ctx, []auditchrepo.Event{want}, "tok-1"); err != nil {
		t.Fatalf("batch insert: %v", err)
	}
	got, err := f.repo.Get(ctx, p, want.ID)

	// Assert
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.RecordedAt.Before(before) || got.RecordedAt.After(time.Now().UTC().Add(time.Minute)) {
		t.Fatalf("RecordedAt = %v, want the server's now() (the repository never supplies it)", got.RecordedAt)
	}
	got.RecordedAt = time.Time{}
	if !got.OccurredAt.Equal(want.OccurredAt) {
		t.Fatalf("OccurredAt = %v, want %v (millisecond precision must survive)", got.OccurredAt, want.OccurredAt)
	}
	got.OccurredAt = want.OccurredAt
	if got != want {
		t.Fatalf("get = %+v, want %+v", got, want)
	}
}

func TestEventRepository_BatchInsertIsIdempotentForTheSameBatchAndToken(t *testing.T) {
	// Arrange: a retry after a lost ack sends the same batch with the same token.
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	batch := []auditchrepo.Event{newEvent(p, 1, baseTime), newEvent(p, 2, baseTime.Add(time.Millisecond))}

	// Act
	first := f.repo.BatchInsert(ctx, batch, "tok-1")
	second := f.repo.BatchInsert(ctx, batch, "tok-1")

	// Assert
	if first != nil || second != nil {
		t.Fatalf("insert errors: first=%v second=%v", first, second)
	}
	if got := physicalRows(t, f.runtime, p); got != 2 {
		t.Fatalf("rows = %d, want 2 (the retried batch must be dropped by block dedup)", got)
	}
}

func TestEventRepository_ReadsHideAnEventResentUnderADifferentToken(t *testing.T) {
	// Arrange: a resend that lands in another batch gets another token (ADR-0044
	// 冪等性(b)(c)), so insert-time dedup cannot catch it.
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	ev := newEvent(p, 1, baseTime)
	for _, tok := range []string{"tok-1", "tok-2"} {
		if err := f.repo.BatchInsert(ctx, []auditchrepo.Event{ev}, tok); err != nil {
			t.Fatalf("insert %s: %v", tok, err)
		}
	}

	// Act
	page, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	admin := f.srv.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	if err := admin.Exec(ctx, `OPTIMIZE TABLE audit.audit_events FINAL`); err != nil {
		t.Fatalf("optimize: %v", err)
	}
	pageAfterMerge, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p})
	if err != nil {
		t.Fatalf("list after merge: %v", err)
	}

	// Assert
	if got := ids(page.Events); !reflect.DeepEqual(got, []string{ev.ID}) {
		t.Fatalf("list = %v, want exactly one row (LIMIT 1 BY id)", got)
	}
	if got := ids(pageAfterMerge.Events); !reflect.DeepEqual(got, []string{ev.ID}) {
		t.Fatalf("list after merge = %v, want exactly one row", got)
	}
	if got := physicalRows(t, f.runtime, p); got != 1 {
		t.Fatalf("physical rows after OPTIMIZE FINAL = %d, want 1", got)
	}
}

func TestEventRepository_BatchInsertRejectsInvalidInputBeforeWritingAnything(t *testing.T) {
	// Arrange
	f := newFixture(t)
	p := project(t)
	valid := newEvent(p, 1, baseTime)
	shortID := newEvent(p, 2, baseTime)
	shortID.ID = "too-short"
	noProject := newEvent("", 3, baseTime)
	noTime := newEvent(p, 4, time.Time{})
	noClass := newEvent(p, 5, baseTime)
	noClass.RetentionClass = ""

	cases := []struct {
		name    string
		events  []auditchrepo.Event
		token   string
		wantErr error
	}{
		{"missing dedup token", []auditchrepo.Event{valid}, "", auditchrepo.ErrDedupTokenRequired},
		{"id is not 26 characters", []auditchrepo.Event{valid, shortID}, "tok", auditchrepo.ErrInvalidEvent},
		{"missing project_id", []auditchrepo.Event{valid, noProject}, "tok", auditchrepo.ErrInvalidEvent},
		{"missing occurred_at", []auditchrepo.Event{valid, noTime}, "tok", auditchrepo.ErrInvalidEvent},
		{"missing retention_class", []auditchrepo.Event{valid, noClass}, "tok", auditchrepo.ErrInvalidEvent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			err := f.repo.BatchInsert(context.Background(), tc.events, tc.token)

			// Assert: nothing is written, not even the valid events of the batch.
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got := physicalRows(t, f.runtime, p); got != 0 {
				t.Fatalf("rows = %d, want 0 (a rejected batch must be all-or-nothing)", got)
			}
		})
	}
}

func TestEventRepository_BatchInsertOfNoEventsIsANoOp(t *testing.T) {
	// Arrange
	f := newFixture(t)

	// Act
	err := f.repo.BatchInsert(context.Background(), nil, "tok")

	// Assert
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestEventRepository_ListRequiresAProjectID(t *testing.T) {
	// Arrange
	f := newFixture(t)

	// Act
	_, err := f.repo.List(context.Background(), auditchrepo.ListFilter{})

	// Assert
	if !errors.Is(err, auditchrepo.ErrProjectIDRequired) {
		t.Fatalf("err = %v, want ErrProjectIDRequired (never an unscoped scan, audit-log-design.md 5章)", err)
	}
}

func TestEventRepository_ListIsScopedToTheProjectAndOrderedNewestFirst(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	other := p + "-other"
	insert(t, f, "tok-mine", newEvent(p, 1, baseTime), newEvent(p, 3, baseTime.Add(2*time.Second)), newEvent(p, 2, baseTime.Add(time.Second)))
	insert(t, f, "tok-theirs", newEvent(other, 9, baseTime.Add(3*time.Second)))

	// Act
	page, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got, want := ids(page.Events), []string{eventID(3), eventID(2), eventID(1)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %v, want %v (only this project, newest first)", got, want)
	}
	if page.Next != nil {
		t.Fatalf("Next = %+v, want nil on the last page", page.Next)
	}
}

func TestEventRepository_ListFilters(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)

	byOperator := newEvent(p, 1, baseTime)
	byOperator.ActorType, byOperator.ActorID = "operator", "op-1"
	denied := newEvent(p, 2, baseTime.Add(time.Second))
	denied.Outcome = "denied"
	otherAction := newEvent(p, 3, baseTime.Add(2*time.Second))
	otherAction.Action = "project.create"
	otherAction.ResourceType, otherAction.ResourceID = "project", "prj-9"
	late := newEvent(p, 4, baseTime.Add(time.Hour))
	insert(t, f, "tok-filters", byOperator, denied, otherAction, late)

	tokyo := time.FixedZone("JST", 9*60*60)
	cases := []struct {
		name   string
		filter auditchrepo.ListFilter
		want   []string
	}{
		{"actor_type", auditchrepo.ListFilter{ActorType: "operator"}, []string{eventID(1)}},
		{"actor_id", auditchrepo.ListFilter{ActorID: "op-1"}, []string{eventID(1)}},
		{"outcome", auditchrepo.ListFilter{Outcome: "denied"}, []string{eventID(2)}},
		{"action", auditchrepo.ListFilter{Action: "project.create"}, []string{eventID(3)}},
		{"resource_type", auditchrepo.ListFilter{ResourceType: "project"}, []string{eventID(3)}},
		{"resource_id", auditchrepo.ListFilter{ResourceID: "prj-9"}, []string{eventID(3)}},
		{"from is inclusive", auditchrepo.ListFilter{From: baseTime.Add(2 * time.Second)}, []string{eventID(4), eventID(3)}},
		{"to is inclusive", auditchrepo.ListFilter{To: baseTime.Add(time.Second)}, []string{eventID(2), eventID(1)}},
		{"from and to in another time zone", auditchrepo.ListFilter{
			From: baseTime.Add(time.Second).In(tokyo), To: baseTime.Add(2 * time.Second).In(tokyo),
		}, []string{eventID(3), eventID(2)}},
		{"filters combine with AND", auditchrepo.ListFilter{ActorType: "user", Outcome: "success"}, []string{eventID(4), eventID(3)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			filter := tc.filter
			filter.ProjectID = p
			page, err := f.repo.List(ctx, filter)

			// Assert
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if got := ids(page.Events); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("list = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestEventRepository_ListFiltersOnValuesContainingABackslash guards against
// CANNOT_PARSE_ESCAPE_SEQUENCE (ClickHouse code 25): the server runs every
// String query parameter through its escape-sequence reader regardless of
// type, so a naive {name:String} bind chokes on a literal backslash. None of
// these fields are charset-restricted on write (services/audit/validate.go),
// so any of them can legitimately contain one (e.g. a DOMAIN\user actor).
func TestEventRepository_ListFiltersOnValuesContainingABackslash(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)

	e := newEvent(p, 1, baseTime)
	e.ActorType = `type\a`
	e.ActorID = `DOMAIN\op-1`
	e.Action = `iam\role_binding.create`
	e.ResourceType = `role\binding`
	e.ResourceID = `rb-1\`
	e.Outcome = `succ\ess`
	insert(t, f, "tok-backslash", e)

	cases := []struct {
		name   string
		filter auditchrepo.ListFilter
	}{
		{"actor_type", auditchrepo.ListFilter{ActorType: e.ActorType}},
		{"actor_id", auditchrepo.ListFilter{ActorID: e.ActorID}},
		{"action", auditchrepo.ListFilter{Action: e.Action}},
		{"resource_type", auditchrepo.ListFilter{ResourceType: e.ResourceType}},
		{"resource_id", auditchrepo.ListFilter{ResourceID: e.ResourceID}},
		{"outcome", auditchrepo.ListFilter{Outcome: e.Outcome}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			filter := tc.filter
			filter.ProjectID = p
			page, err := f.repo.List(ctx, filter)

			// Assert
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if got := ids(page.Events); !reflect.DeepEqual(got, []string{eventID(1)}) {
				t.Fatalf("list = %v, want %v", got, []string{eventID(1)})
			}
		})
	}
}

func TestEventRepository_ListKeysetPaginationVisitsEveryEventExactlyOnce(t *testing.T) {
	// Arrange: millisecond-apart events inside one second, and two events with
	// an identical occurred_at that only the id tie-breaks. A cursor that lost
	// sub-second precision or ignored the id would skip or repeat rows.
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	tie := baseTime.Add(2 * time.Millisecond)
	insert(t, f, "tok-page",
		newEvent(p, 1, baseTime),
		newEvent(p, 2, baseTime.Add(time.Millisecond)),
		newEvent(p, 3, tie),
		newEvent(p, 4, tie),
		newEvent(p, 5, baseTime.Add(3*time.Millisecond)),
	)
	want := []string{eventID(5), eventID(4), eventID(3), eventID(2), eventID(1)}

	// Act
	var got []string
	var cursor *auditchrepo.Cursor
	pages := 0
	for {
		page, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p, PageSize: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("list page %d: %v", pages, err)
		}
		got = append(got, ids(page.Events)...)
		pages++
		if page.Next == nil {
			break
		}
		cursor = page.Next
		if pages > len(want) {
			t.Fatalf("pagination did not terminate: %v", got)
		}
	}

	// Assert
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("visited %v, want %v", got, want)
	}
	if pages != 3 {
		t.Fatalf("pages = %d, want 3 (2+2+1)", pages)
	}
}

func TestEventRepository_ListPagesStayFullWhenPhysicalDuplicatesArePresent(t *testing.T) {
	// Arrange: event 2 is stored twice (resent under another token). Dedup must
	// happen before LIMIT, or a page would come back short with a duplicate
	// eating a slot.
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	insert(t, f, "tok-a", newEvent(p, 1, baseTime), newEvent(p, 2, baseTime.Add(time.Second)), newEvent(p, 3, baseTime.Add(2*time.Second)))
	insert(t, f, "tok-b", newEvent(p, 2, baseTime.Add(time.Second)))

	// Act
	first, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p, PageSize: 2})
	if err != nil {
		t.Fatalf("list first: %v", err)
	}
	second, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p, PageSize: 2, Cursor: first.Next})
	if err != nil {
		t.Fatalf("list second: %v", err)
	}

	// Assert
	if got, want := ids(first.Events), []string{eventID(3), eventID(2)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first page = %v, want %v", got, want)
	}
	if got, want := ids(second.Events), []string{eventID(1)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("second page = %v, want %v", got, want)
	}
}

func TestEventRepository_ListUsesTheDefaultPageSizeWhenNoneIsGiven(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	events := make([]auditchrepo.Event, 0, auditchrepo.DefaultPageSize+1)
	for i := 1; i <= auditchrepo.DefaultPageSize+1; i++ {
		events = append(events, newEvent(p, i, baseTime.Add(time.Duration(i)*time.Millisecond)))
	}
	insert(t, f, "tok-default", events...)

	// Act
	page, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: p})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Events) != auditchrepo.DefaultPageSize {
		t.Fatalf("len = %d, want DefaultPageSize %d", len(page.Events), auditchrepo.DefaultPageSize)
	}
	if page.Next == nil {
		t.Fatal("Next = nil, want a cursor because one more event exists")
	}
}

func TestEventRepository_GetOnlyFindsTheEventInsideItsOwnProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newFixture(t)
	p := project(t)
	insert(t, f, "tok-get", newEvent(p, 1, baseTime))

	cases := []struct {
		name      string
		projectID string
		eventID   string
	}{
		{"unknown event id", p, eventID(99)},
		{"another project's project_id", p + "-other", eventID(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			_, err := f.repo.Get(ctx, tc.projectID, tc.eventID)

			// Assert
			if !errors.Is(err, auditchrepo.ErrNotFound) {
				t.Fatalf("err = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestEventRepository_GetRequiresAProjectID(t *testing.T) {
	// Arrange
	f := newFixture(t)

	// Act
	_, err := f.repo.Get(context.Background(), "", eventID(1))

	// Assert
	if !errors.Is(err, auditchrepo.ErrProjectIDRequired) {
		t.Fatalf("err = %v, want ErrProjectIDRequired", err)
	}
}

func TestEventRepository_HasNoUpdateOrDeletePath(t *testing.T) {
	// Arrange: audit-log-design.md 4.4節 — no application API can rewrite or
	// remove events; pruning is a separate, purpose-built path (Phase 7).
	forbidden := []string{"update", "delete", "drop", "truncate", "remove", "alter", "optimize", "exec", "mutate"}
	typ := reflect.TypeFor[*auditchrepo.EventRepository]()

	// Act / Assert
	for method := range typ.Methods() {
		name := strings.ToLower(method.Name)
		for _, word := range forbidden {
			if strings.Contains(name, word) {
				t.Errorf("EventRepository exposes %s, which suggests a write path other than BatchInsert", method.Name)
			}
		}
	}
}
