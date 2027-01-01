package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notificationrepo"
)

// seedEvent creates a minimal notification_events row with the given id and
// scope, for tests whose focus is a different table (recipients, reads,
// unread listing) that only need some event to reference.
func seedEvent(t *testing.T, ctx context.Context, events *notificationrepo.EventRepository, id, scope string) {
	t.Helper()
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID:            id,
		EventType:     "build.completed",
		SourceService: "build",
		Scope:         scope,
		OccurredAt:    time.Now().UTC(),
		Payload:       `{}`,
	}}); err != nil {
		t.Fatalf("seed event %s: %v", id, err)
	}
}
