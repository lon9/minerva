package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/lon9/minerva/db/notificationrepo"
)

const (
	destinationDisabledEventType = "notification.destinations.disabled"
	destinationDisabledSource    = "notification"
)

// eventWriter is the subset of *notificationrepo.EventRepository DestinationDisabledEvents needs.
type eventWriter interface {
	CreateBatch(ctx context.Context, events []notificationrepo.Event) ([]notificationrepo.EventOutcome, error)
	Notify(ctx context.Context, recipientID string) error
}

// DestinationDisabledEvents tells a destination's creator, through their notification bell,
// that the destination was switched off after repeated delivery failures (ADR-0135
// Decision 6). It writes a PRINCIPAL-scope event straight to the store: a PRINCIPAL event has
// no recipients to resolve, and the destination's own channel is the one that just failed.
type DestinationDisabledEvents struct {
	events eventWriter
	logger *slog.Logger
}

// NewDestinationDisabledEvents wires the notifier. logger may be nil.
func NewDestinationDisabledEvents(events eventWriter, logger *slog.Logger) *DestinationDisabledEvents {
	if logger == nil {
		logger = slog.Default()
	}
	return &DestinationDisabledEvents{events: events, logger: logger}
}

var _ DestinationDisabledNotifier = (*DestinationDisabledEvents)(nil)

// DestinationDisabled is best-effort: failing to tell the creator never blocks delivery. The
// message names the destination only - never its host, fingerprint or URL.
func (n *DestinationDisabledEvents) DestinationDisabled(ctx context.Context, d notificationrepo.Destination) {
	payload, _ := json.Marshal(map[string]string{
		"title":   fmt.Sprintf("Notification destination %q was disabled", d.Name),
		"message": "Deliveries kept failing, so it was switched off. Fix the webhook and enable it again.",
	})
	creator := d.CreatedBy
	event := notificationrepo.Event{
		ID:            ulid.Make().String(),
		EventType:     destinationDisabledEventType,
		SourceService: destinationDisabledSource,
		Scope:         "PRINCIPAL",
		Severity:      "ERROR",
		PrincipalID:   &creator,
		OccurredAt:    time.Now().UTC(),
		Payload:       string(payload),
	}
	if _, err := n.events.CreateBatch(ctx, []notificationrepo.Event{event}); err != nil {
		n.logger.WarnContext(ctx, "notification-worker: could not tell a destination's creator it was disabled", "destination_id", d.ID, "error", err)
		return
	}
	if err := n.events.Notify(ctx, creator); err != nil {
		n.logger.WarnContext(ctx, "notification-worker: waking a destination creator's bell failed", "destination_id", d.ID, "error", err)
	}
}
