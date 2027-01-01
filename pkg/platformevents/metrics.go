package platformevents

import "context"

// Reasons an event was dropped without reaching notification-worker. They
// label the drop metric, so they are a closed set.
const (
	// DropQueueFull: the bounded queue was full and the oldest event was shed.
	DropQueueFull = "queue_full"
	// DropShutdown: the client was shut down, or its Shutdown deadline passed
	// while the worker was unreachable, before the event could be sent.
	DropShutdown = "shutdown"
	// DropRefused: notification-worker refused the batch (or, after the batch
	// was split, this one event) as malformed, which no resend can fix.
	DropRefused = "refused"
	// DropOversized: the event alone was too large to send (its string fields
	// total more than the client's per-event cap).
	DropOversized = "oversized"
)

// Metrics is what the client reports. The production implementation is
// OTel-backed (NewOTelMetrics); tests use a fake.
type Metrics interface {
	// Sent counts events notification-worker committed.
	Sent(ctx context.Context, n int)
	// Rejected counts events notification-worker refused in validation. They
	// are not resent.
	Rejected(ctx context.Context, n int)
	// Dropped counts events lost before notification-worker answered for
	// them, labelled by one of the Drop* reasons.
	Dropped(ctx context.Context, reason string, n int)
	// ObserveQueueLength registers length to be read, for source, whenever
	// the metric is collected. The client calls it once, at construction, and
	// calls the returned function when it shuts down.
	ObserveQueueLength(source string, length func() int) (unregister func())
}

// nopMetrics discards everything. It is the default when no Metrics is given.
type nopMetrics struct{}

func (nopMetrics) Sent(context.Context, int)                    {}
func (nopMetrics) Rejected(context.Context, int)                {}
func (nopMetrics) Dropped(context.Context, string, int)         {}
func (nopMetrics) ObserveQueueLength(string, func() int) func() { return func() {} }
