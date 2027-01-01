package trigger

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// ErrConsumerGone means the Subscription's Consumer no longer exists (the
// Subscription or its Topic was deleted). The caller stops the trigger instead
// of retrying.
var ErrConsumerGone = errors.New("trigger: the subscription's consumer no longer exists")

// errBackoff is how long the Runner waits after a failed pull, so a NATS
// outage does not become a busy loop.
const errBackoff = 2 * time.Second

// Runner pulls one Subscription and delivers its messages, one at a time and
// in order, so a slow Function is never handed more than one call from this
// trigger.
type Runner struct {
	Consumer  jetstream.Consumer
	Delivery  Delivery
	BatchSize int
	// FetchWait is how long one pull waits for messages.
	FetchWait time.Duration
	// NakDelay is how long a failed message waits before redelivery.
	NakDelay time.Duration
	// Metrics receives one report per handled message; nil discards them.
	Metrics Metrics
	// Exhausted, when set, is called when a failed delivery was the message's
	// last allowed one (the Consumer's max_deliver), so it is dropped.
	Exhausted func()
	Logger    *slog.Logger
}

// Run loops until ctx is cancelled (returning nil) or the Consumer is gone
// (returning ErrConsumerGone).
func (r Runner) Run(ctx context.Context) error {
	logger := r.Logger
	if logger == nil {
		logger = slog.Default()
	}
	maxDeliver := consumerMaxDeliver(r.Consumer)
	for ctx.Err() == nil {
		batch, err := r.Consumer.Fetch(r.BatchSize, jetstream.FetchMaxWait(r.FetchWait))
		if err != nil {
			if r.consumerGone(ctx, err) {
				return ErrConsumerGone
			}
			logger.Warn("function-trigger: pull failed", "error", err)
			if !sleep(ctx, errBackoff) {
				return nil
			}
			continue
		}
		for msg := range batch.Messages() {
			r.handle(ctx, logger, msg, maxDeliver)
		}
		if err := batch.Error(); err != nil {
			if r.consumerGone(ctx, err) {
				return ErrConsumerGone
			}
			logger.Warn("function-trigger: pull ended with an error", "error", err)
			if !sleep(ctx, errBackoff) {
				return nil
			}
		}
	}
	return nil
}

// consumerGone reports whether a failed pull is because the Consumer was
// deleted. A pull on a missing Consumer surfaces as "no responders", which a
// NATS outage can also cause, so the Consumer is asked directly.
func (r Runner) consumerGone(ctx context.Context, pullErr error) bool {
	if errors.Is(pullErr, jetstream.ErrConsumerNotFound) || errors.Is(pullErr, jetstream.ErrConsumerDeleted) {
		return true
	}
	if !errors.Is(pullErr, nats.ErrNoResponders) {
		return false
	}
	_, err := r.Consumer.Info(ctx)
	return errors.Is(err, jetstream.ErrConsumerNotFound)
}

func (r Runner) handle(ctx context.Context, logger *slog.Logger, msg jetstream.Msg, maxDeliver int) {
	metrics := r.Metrics
	if metrics == nil {
		metrics = nopMetrics{}
	}
	start := time.Now()
	if err := r.Delivery.Deliver(ctx, msg); err != nil {
		metrics.Delivery(ctx, ResultNak, time.Since(start))
		logger.Warn("function-trigger: delivery failed, message will be redelivered", "error", err)
		if nakErr := msg.NakWithDelay(r.NakDelay); nakErr != nil {
			logger.Warn("function-trigger: nak failed", "error", nakErr)
		}
		if r.Exhausted != nil && maxDeliver > 0 && deliveries(msg) >= maxDeliver {
			r.Exhausted()
		}
		return
	}
	elapsed := time.Since(start)
	if err := msg.Ack(); err != nil {
		// The Function already handled it; the Consumer will redeliver after
		// ack_wait, which is the at-least-once contract.
		metrics.Delivery(ctx, ResultAckFailed, elapsed)
		logger.Warn("function-trigger: ack failed", "error", err)
		return
	}
	metrics.Delivery(ctx, ResultDelivered, elapsed)
}

// consumerMaxDeliver is the Consumer's delivery limit, 0 when it has none.
func consumerMaxDeliver(c jetstream.Consumer) int {
	if info := c.CachedInfo(); info != nil && info.Config.MaxDeliver > 0 {
		return info.Config.MaxDeliver
	}
	return 0
}

func deliveries(msg jetstream.Msg) int {
	md, err := msg.Metadata()
	if err != nil {
		return 0
	}
	return int(md.NumDelivered)
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
