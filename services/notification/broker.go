package notification

import (
	"context"
	"sync"
)

// Notifier is services/notification's view of
// db/notificationrepo.EventRepository.Notify: it issues a Postgres NOTIFY so
// any notification-admin replica's Listener can wake a local
// WatchNotifications stream for recipientID. IngestServer and FanOutService
// call it best-effort after a successful write (design doc 6章): its
// failure is logged, never surfaced to the sender, since
// notification_events - not the NOTIFY channel - is the source of truth.
type Notifier interface {
	Notify(ctx context.Context, recipientID string) error
}

// nopNotifier is the default Notifier when none is configured - matching
// nopFanOut/nopMetrics's shape, so a worker not yet wired for real-time
// delivery still stores events (Phase 3 behavior) rather than failing to
// start.
type nopNotifier struct{}

func (nopNotifier) Notify(context.Context, string) error { return nil }

func (nopNotifier) NotifyBatch(context.Context, []string) error { return nil }

// GlobalRecipient is the Notify/NOTIFY payload used for GLOBAL-scope events
// (db/notificationrepo.EventRepository.Notify): there is no single
// recipient, so Broker.Publish wakes every local subscriber regardless of
// their own recipient id (design doc 6章 last bullet -
// notificationrepo's visibilityPredicate already makes every GLOBAL event
// visible to every recipient).
const GlobalRecipient = "*"

// Broker is one notification-admin replica's in-process pub/sub: it fans a
// Postgres NOTIFY payload (relayed by Listener) out to every local
// WatchNotifications stream subscribed to that recipient. It carries no
// event data itself - just a wake signal - because the stream re-queries
// EventReader for what actually changed (design doc 6章: NOTIFY is
// fire-and-forget, notification_events is the source of truth).
type Broker struct {
	mu   sync.Mutex
	subs map[string][]chan struct{}
}

// NewBroker returns an empty Broker.
func NewBroker() *Broker {
	return &Broker{subs: make(map[string][]chan struct{})}
}

// Subscribe registers a wake channel for recipientID. The returned channel
// receives an empty struct (coalesced - a burst of Publish calls before it
// is drained still surfaces as a single pending wake) whenever Publish is
// called for recipientID or for GlobalRecipient. unsubscribe must be called
// exactly once, typically via defer, to stop future wakes and let the
// registration be garbage collected.
func (b *Broker) Subscribe(recipientID string) (wake <-chan struct{}, unsubscribe func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[recipientID] = append(b.subs[recipientID], ch)
	b.mu.Unlock()

	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		chans := b.subs[recipientID]
		for i, c := range chans {
			if c == ch {
				b.subs[recipientID] = append(chans[:i:i], chans[i+1:]...)
				break
			}
		}
		if len(b.subs[recipientID]) == 0 {
			delete(b.subs, recipientID)
		}
	}
}

// Publish wakes every local subscriber of recipientID. recipientID ==
// GlobalRecipient wakes every local subscriber of every recipient instead
// (GLOBAL-scope events, visible to everyone).
func (b *Broker) Publish(recipientID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if recipientID == GlobalRecipient {
		for _, chans := range b.subs {
			wakeAll(chans)
		}
		return
	}
	wakeAll(b.subs[recipientID])
}

// subscriberCount reports how many local subscribers recipientID currently
// has. Test-only: it lets a test wait for a WatchNotifications handler's
// Subscribe to actually happen before it Publishes, instead of racing a
// client call that has returned against a server goroutine that may not
// have run yet.
func (b *Broker) subscriberCount(recipientID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs[recipientID])
}

// wakeAll sends a non-blocking wake to each channel: one already holding an
// undelivered wake is left alone (default case), since the next drain will
// still pick up everything published so far via the stream's re-query.
func wakeAll(chans []chan struct{}) {
	for _, ch := range chans {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
