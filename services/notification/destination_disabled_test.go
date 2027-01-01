package notification

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/notificationrepo"
)

type fakeEventWriter struct {
	err      error
	events   []notificationrepo.Event
	notified []string
}

func (f *fakeEventWriter) CreateBatch(_ context.Context, events []notificationrepo.Event) ([]notificationrepo.EventOutcome, error) {
	f.events = append(f.events, events...)
	return make([]notificationrepo.EventOutcome, len(events)), f.err
}

func (f *fakeEventWriter) Notify(_ context.Context, recipientID string) error {
	f.notified = append(f.notified, recipientID)
	return nil
}

func TestDestinationDisabledEvents_TellsTheCreatorThroughTheirBell(t *testing.T) {
	// Arrange
	w := &fakeEventWriter{}
	n := NewDestinationDisabledEvents(w, nil)
	d := notificationrepo.Destination{ID: "d1", Name: "ops-slack", Channel: "SLACK", CreatedBy: "user-1", DisabledReason: "disabled after repeated delivery failures"}

	// Act
	n.DestinationDisabled(context.Background(), d)

	// Assert
	if len(w.events) != 1 {
		t.Fatalf("events = %d, want 1", len(w.events))
	}
	e := w.events[0]
	if e.Scope != "PRINCIPAL" || e.PrincipalID == nil || *e.PrincipalID != "user-1" || e.Severity != "ERROR" || e.EventType != "notification.destinations.disabled" {
		t.Fatalf("event = %+v, want an ERROR PRINCIPAL event for user-1", e)
	}
	if !strings.Contains(e.Payload, "ops-slack") {
		t.Errorf("payload %q does not name the destination", e.Payload)
	}
	if len(w.notified) != 1 || w.notified[0] != "user-1" {
		t.Errorf("notified = %v, want the creator woken", w.notified)
	}
}

func TestDestinationDisabledEvents_NeverLeaksTheWebhookURL(t *testing.T) {
	// Arrange
	w := &fakeEventWriter{}
	d := notificationrepo.Destination{ID: "d1", Name: "ops", CreatedBy: "u", WebhookHost: "hooks.slack.com", WebhookFingerprint: "abcd"}

	// Act
	NewDestinationDisabledEvents(w, nil).DestinationDisabled(context.Background(), d)

	// Assert: only the name is shown, not the host or any secret-derived value.
	if p := w.events[0].Payload; strings.Contains(p, "hooks.slack.com") || strings.Contains(p, "abcd") {
		t.Fatalf("payload %q exposes webhook details", p)
	}
}

func TestDestinationDisabledEvents_AWriteFailureIsLoggedNotPanicked(t *testing.T) {
	w := &fakeEventWriter{err: errors.New("db down")}

	NewDestinationDisabledEvents(w, nil).DestinationDisabled(context.Background(), notificationrepo.Destination{ID: "d1", CreatedBy: "u"})

	if len(w.notified) != 0 {
		t.Fatalf("woke the creator although the event was not stored: %v", w.notified)
	}
}
