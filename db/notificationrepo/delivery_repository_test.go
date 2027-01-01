package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func seedEventWith(t *testing.T, ctx context.Context, events *notificationrepo.EventRepository, id, scope string, projectID *string, eventType, severity string) {
	t.Helper()
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID: id, EventType: eventType, SourceService: "build", Scope: scope, Severity: severity,
		ProjectID: projectID, OccurredAt: time.Now().UTC(), Payload: `{}`,
	}}); err != nil {
		t.Fatalf("seed event %s: %v", id, err)
	}
}

func TestDeliveryRepository_EnqueueForEventMatchesDestinations(t *testing.T) {
	tests := []struct {
		name      string
		event     func() (scope string, projectID *string, eventType, severity string)
		dest      func() notificationrepo.Destination
		wantQueue bool
	}{
		{"project destination takes its own project's event",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.completed", "INFO" },
			func() notificationrepo.Destination { return newDestination("d", "PROJECT", strPtr("p1"), "n") }, true},
		{"project destination ignores another project's event",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p2"), "build.completed", "INFO" },
			func() notificationrepo.Destination { return newDestination("d", "PROJECT", strPtr("p1"), "n") }, false},
		{"platform destination takes operator events",
			func() (string, *string, string, string) { return "OPERATOR", nil, "alert.firing", "ERROR" },
			func() notificationrepo.Destination { return newDestination("d", "PLATFORM", nil, "n") }, true},
		{"platform destination ignores project events",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.completed", "INFO" },
			func() notificationrepo.Destination { return newDestination("d", "PLATFORM", nil, "n") }, false},
		{"project destination never takes operator events",
			func() (string, *string, string, string) { return "OPERATOR", nil, "alert.firing", "ERROR" },
			func() notificationrepo.Destination { return newDestination("d", "PROJECT", strPtr("p1"), "n") }, false},
		{"principal and global events are never sent to destinations",
			func() (string, *string, string, string) { return "GLOBAL", nil, "x.y", "ERROR" },
			func() notificationrepo.Destination { return newDestination("d", "PLATFORM", nil, "n") }, false},
		{"prefix filter matches",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.completed", "INFO" },
			func() notificationrepo.Destination {
				d := newDestination("d", "PROJECT", strPtr("p1"), "n")
				d.EventTypePrefixes = []string{"release.", "build."}
				return d
			}, true},
		{"prefix filter rejects",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.completed", "INFO" },
			func() notificationrepo.Destination {
				d := newDestination("d", "PROJECT", strPtr("p1"), "n")
				d.EventTypePrefixes = []string{"release."}
				return d
			}, false},
		{"severity below the minimum is skipped",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.completed", "WARNING" },
			func() notificationrepo.Destination {
				d := newDestination("d", "PROJECT", strPtr("p1"), "n")
				d.MinSeverity = "ERROR"
				return d
			}, false},
		{"severity at the minimum is sent",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.failed", "ERROR" },
			func() notificationrepo.Destination {
				d := newDestination("d", "PROJECT", strPtr("p1"), "n")
				d.MinSeverity = "WARNING"
				return d
			}, true},
		{"disabled destination is skipped",
			func() (string, *string, string, string) { return "PROJECT", strPtr("p1"), "build.completed", "INFO" },
			func() notificationrepo.Destination {
				d := newDestination("d", "PROJECT", strPtr("p1"), "n")
				d.Enabled = false
				return d
			}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ctx := context.Background()
			pool := dbtest.NewPostgres(t)
			events := notificationrepo.NewEventRepository(pool)
			dests := notificationrepo.NewDestinationRepository(pool)
			deliveries := notificationrepo.NewDeliveryRepository(pool)
			scope, projectID, eventType, severity := tc.event()
			seedEventWith(t, ctx, events, "e1", scope, projectID, eventType, severity)
			if err := dests.Create(ctx, tc.dest()); err != nil {
				t.Fatalf("create destination: %v", err)
			}

			// Act
			n, err := deliveries.EnqueueForEvent(ctx, "e1", time.Now())

			// Assert
			if err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			if (n == 1) != tc.wantQueue {
				t.Fatalf("queued = %d, want queued=%v", n, tc.wantQueue)
			}
		})
	}
}

func TestDeliveryRepository_EnqueueForEventIsIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	dests := notificationrepo.NewDestinationRepository(pool)
	deliveries := notificationrepo.NewDeliveryRepository(pool)
	seedProjectEvent(t, ctx, events, "e1", "p1")
	if err := dests.Create(ctx, newDestination("d1", "PROJECT", strPtr("p1"), "n")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := deliveries.EnqueueForEvent(ctx, "e1", time.Now()); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}

	// Act: a retried fan-out enqueues the same event again.
	n, err := deliveries.EnqueueForEvent(ctx, "e1", time.Now())

	// Assert
	if err != nil || n != 0 {
		t.Fatalf("second enqueue = %d, %v; want 0 new rows and no error", n, err)
	}
}

func TestDeliveryRepository_EnqueueForDeletedEventIsANoOp(t *testing.T) {
	// Arrange
	deliveries := notificationrepo.NewDeliveryRepository(dbtest.NewPostgres(t))

	// Act
	n, err := deliveries.EnqueueForEvent(context.Background(), "gone", time.Now())

	// Assert
	if err != nil || n != 0 {
		t.Fatalf("enqueue = %d, %v; want 0, nil", n, err)
	}
}

func TestEventRepository_DeleteByProjectIDRemovesItsDeliveriesAndDestinations(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	dests := notificationrepo.NewDestinationRepository(pool)
	deliveries := notificationrepo.NewDeliveryRepository(pool)
	seedProjectEvent(t, ctx, events, "e-doomed", "p-doomed")
	seedProjectEvent(t, ctx, events, "e-kept", "p-kept")
	for _, d := range []notificationrepo.Destination{
		newDestination("d-doomed", "PROJECT", strPtr("p-doomed"), "n"),
		newDestination("d-kept", "PROJECT", strPtr("p-kept"), "n"),
		newDestination("d-plat", "PLATFORM", nil, "n"),
	} {
		if err := dests.Create(ctx, d); err != nil {
			t.Fatalf("create %s: %v", d.ID, err)
		}
	}
	for _, e := range []string{"e-doomed", "e-kept"} {
		if _, err := deliveries.EnqueueForEvent(ctx, e, time.Now()); err != nil {
			t.Fatalf("enqueue %s: %v", e, err)
		}
	}

	// Act
	_, err := events.DeleteByProjectID(ctx, "p-doomed")

	// Assert
	if err != nil {
		t.Fatalf("delete by project: %v", err)
	}
	for table, want := range map[string]int{"notification_deliveries": 1, "notification_destinations": 2} {
		var got int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&got); err != nil || got != want {
			t.Errorf("%s rows = %d (err %v), want %d", table, got, err, want)
		}
	}
}
