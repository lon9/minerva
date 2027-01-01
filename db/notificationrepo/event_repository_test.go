package notificationrepo_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func TestEventRepository_CreateBatchStoresEveryField(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	occurredAt := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	projectID := "proj-1"
	event := notificationrepo.Event{
		ID:            "e-create-1",
		EventType:     "project.created",
		SourceService: "project",
		Scope:         "PROJECT",
		ProjectID:     &projectID,
		OccurredAt:    occurredAt,
		Payload:       `{"name":"demo"}`,
	}

	// Act
	duplicates, err := events.CreateBatch(ctx, []notificationrepo.Event{event})

	// Assert
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if len(duplicates) != 1 || duplicates[0] != notificationrepo.EventStored {
		t.Fatalf("outcomes = %v, want [EventStored]", duplicates)
	}
	var gotType, gotSource, gotScope, gotProjectID, gotPayload string
	var gotPrincipalID *string
	var gotOccurredAt time.Time
	scanErr := pool.QueryRow(ctx,
		`SELECT event_type, source_service, scope, project_id, principal_id, occurred_at, payload
		 FROM notification_events WHERE id = $1`, event.ID,
	).Scan(&gotType, &gotSource, &gotScope, &gotProjectID, &gotPrincipalID, &gotOccurredAt, &gotPayload)
	if scanErr != nil {
		t.Fatalf("select back: %v", scanErr)
	}
	if gotType != event.EventType || gotSource != event.SourceService || gotScope != event.Scope {
		t.Fatalf("got type=%s source=%s scope=%s, want type=%s source=%s scope=%s",
			gotType, gotSource, gotScope, event.EventType, event.SourceService, event.Scope)
	}
	if gotProjectID != projectID {
		t.Fatalf("project_id = %q, want %q", gotProjectID, projectID)
	}
	if gotPrincipalID != nil {
		t.Fatalf("principal_id = %v, want nil", *gotPrincipalID)
	}
	if !gotOccurredAt.Equal(occurredAt) {
		t.Fatalf("occurred_at = %v, want %v", gotOccurredAt, occurredAt)
	}
	// JSONB round-trips through Postgres's own canonical text form (e.g. adds
	// a space after ":"), so compare parsed structure rather than raw bytes.
	var gotJSON, wantJSON any
	if err := json.Unmarshal([]byte(gotPayload), &gotJSON); err != nil {
		t.Fatalf("unmarshal got payload: %v", err)
	}
	if err := json.Unmarshal([]byte(event.Payload), &wantJSON); err != nil {
		t.Fatalf("unmarshal want payload: %v", err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("payload = %q, want %q", gotPayload, event.Payload)
	}
}

func TestEventRepository_CreateBatchStoresMultipleEventsInOneCall(t *testing.T) {
	// Arrange: PublishEvents receives many events in one RPC call
	// (the loadtest-notification-worker-publishevents record (git history)'s N+1
	// finding: a single-row INSERT per event, in a loop, does not scale), so
	// CreateBatch must accept them all and commit them in one round trip.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	batch := []notificationrepo.Event{
		{ID: "e-batch-1", EventType: "project.created", SourceService: "project", Scope: "GLOBAL", OccurredAt: time.Now().UTC(), Payload: `{}`},
		{ID: "e-batch-2", EventType: "project.created", SourceService: "project", Scope: "GLOBAL", OccurredAt: time.Now().UTC(), Payload: `{}`},
		{ID: "e-batch-3", EventType: "project.created", SourceService: "project", Scope: "GLOBAL", OccurredAt: time.Now().UTC(), Payload: `{}`},
	}

	// Act
	duplicates, err := events.CreateBatch(ctx, batch)

	// Assert
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if len(duplicates) != 3 || duplicates[0] != notificationrepo.EventStored || duplicates[1] != notificationrepo.EventStored || duplicates[2] != notificationrepo.EventStored {
		t.Fatalf("outcomes = %v, want [EventStored EventStored EventStored]", duplicates)
	}
	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM notification_events WHERE id = ANY($1)`,
		[]string{"e-batch-1", "e-batch-2", "e-batch-3"},
	).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Fatalf("stored %d rows, want 3", count)
	}
}

func TestEventRepository_CreateBatchReportsDuplicateForAnIDAlreadyStored(t *testing.T) {
	// Arrange: notification-worker resends under the same ID (design doc
	// 3.2節: "同じIDの再送は無視する") and must be able to tell a resend apart
	// from a newly accepted event, even when the resend arrives mixed with
	// new events in the same PublishEvents call.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	existing := notificationrepo.Event{ID: "e-dup-1", EventType: "project.created", SourceService: "project", Scope: "GLOBAL", OccurredAt: time.Now().UTC(), Payload: `{}`}
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{existing}); err != nil {
		t.Fatalf("seed create: %v", err)
	}
	fresh := notificationrepo.Event{ID: "e-fresh-1", EventType: "project.created", SourceService: "project", Scope: "GLOBAL", OccurredAt: time.Now().UTC(), Payload: `{}`}

	// Act
	duplicates, err := events.CreateBatch(ctx, []notificationrepo.Event{existing, fresh})

	// Assert
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if len(duplicates) != 2 || duplicates[0] != notificationrepo.EventDuplicate || duplicates[1] != notificationrepo.EventStored {
		t.Fatalf("outcomes = %v, want [EventDuplicate EventStored]", duplicates)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_events WHERE id = $1`, existing.ID).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("stored %d rows for the resent id, want 1 (resend must not duplicate the row)", count)
	}
}

func TestEventRepository_CreateBatchReportsDuplicateForARepeatedIDWithinTheSameCall(t *testing.T) {
	// Arrange: two events sharing an ID inside one CreateBatch call - only
	// the first can actually be stored, so the second must be reported as a
	// duplicate of it even though neither existed before this call.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	first := notificationrepo.Event{ID: "e-intra-1", EventType: "project.created", SourceService: "project", Scope: "GLOBAL", OccurredAt: time.Now().UTC(), Payload: `{}`}
	second := first

	// Act
	duplicates, err := events.CreateBatch(ctx, []notificationrepo.Event{first, second})

	// Assert
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if len(duplicates) != 2 || duplicates[0] != notificationrepo.EventStored || duplicates[1] != notificationrepo.EventDuplicate {
		t.Fatalf("outcomes = %v, want [EventStored EventDuplicate]", duplicates)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_events WHERE id = $1`, first.ID).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("stored %d rows for the intra-batch repeated id, want 1", count)
	}
}

func TestEventRepository_CreateBatchWithEmptySliceIsANoop(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)

	// Act
	duplicates, err := events.CreateBatch(ctx, nil)

	// Assert
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if len(duplicates) != 0 {
		t.Fatalf("duplicates = %v, want empty", duplicates)
	}
}
