package notification

import (
	"context"
	"fmt"
	"time"

	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// deliveryEnqueuer is the subset of *notificationrepo.DeliveryRepository DeliveryFanOut needs.
type deliveryEnqueuer interface {
	EnqueueForEvent(ctx context.Context, eventID string, dueAt time.Time) (int64, error)
}

// DeliveryFanOut queues the external-destination deliveries (Slack / Discord, ADR-0135) of
// a PROJECT / OPERATOR scope event, then runs the recipient fan-out (the notification bell)
// if there is one. It is a RecipientFanOut so the FanOutWorker drives both: the event stays
// pending until both succeed, and both steps are idempotent, so a retry converges.
//
// The deliveries are queued first, so a destination still gets its message while IAM is
// down and recipient resolution fails (the event is retried for the bell afterwards).
type DeliveryFanOut struct {
	next     RecipientFanOut
	enqueuer deliveryEnqueuer
	now      func() time.Time
}

// NewDeliveryFanOut wraps next, which may be nil when only destinations are in use.
func NewDeliveryFanOut(next RecipientFanOut, enqueuer deliveryEnqueuer) *DeliveryFanOut {
	return &DeliveryFanOut{next: next, enqueuer: enqueuer, now: time.Now}
}

var _ RecipientFanOut = (*DeliveryFanOut)(nil)

func (f *DeliveryFanOut) FanOut(ctx context.Context, eventID string, e *notificationv1.NotificationEvent, sourceService string) error {
	switch e.GetScope() {
	case notificationv1.Scope_SCOPE_PROJECT, notificationv1.Scope_SCOPE_OPERATOR:
		if _, err := f.enqueuer.EnqueueForEvent(ctx, eventID, f.now()); err != nil {
			return fmt.Errorf("notification: queue destination deliveries for event %s: %w", eventID, err)
		}
	}
	if f.next == nil {
		return nil
	}
	return f.next.FanOut(ctx, eventID, e, sourceService)
}
