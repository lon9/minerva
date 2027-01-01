package pubsub

import (
	"context"

	"github.com/lon9/minerva/pkg/platformevents"
)

// Notification event_types PubSub Service publishes. Named resource.verb
// ("pubsub" is implied by source_service), like services/routing/notification.go.
// Only transitions the Project's admins can act on are notified.
const (
	notificationEventTypeAccountSuspended = "account.suspended"
	notificationEventTypeAccountResumed   = "account.resumed"
)

// notifier publishes domain events. The zero value publishes nothing, and
// publishing never changes an operation's result: platformevents.Recorder.Record
// neither blocks nor fails.
type notifier struct{ rec platformevents.Recorder }

// accountEvent tells the Project its messaging Account changed state. The
// payload is empty: the operator's suspend reason is an internal note that
// stays in the audit log.
func (n notifier) accountEvent(ctx context.Context, eventType string, severity platformevents.Severity, projectID string) {
	if n.rec == nil {
		return
	}
	n.rec.Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: projectID,
	})
}

// WithPlatformNotifications makes the PlatformServer tell the owning Project
// when its Account is suspended or resumed. A nil recorder is a no-op.
func WithPlatformNotifications(r platformevents.Recorder) PlatformOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.notify = notifier{rec: r}
		}
	}
}
