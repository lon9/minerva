package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lon9/minerva/db/notificationrepo"
)

// Defaults for DeliveryWorkerConfig fields left at zero (ADR-0135 Decision 6).
const (
	defaultDeliveryBatchSize    = 20
	defaultDeliveryLease        = 2 * time.Minute
	defaultDeliveryInterval     = time.Second
	defaultDeliveryConcurrency  = 4
	defaultDeliveryMinInterval  = time.Second
	defaultDeliveryMaxAttempts  = 8
	defaultDeliveryBackoffBase  = 30 * time.Second
	defaultDeliveryDisableAfter = 5
	defaultDeliveryRetention    = 30 * 24 * time.Hour
	deliveryCleanupEvery        = time.Hour
	maxRetryAfter               = 10 * time.Minute
	destinationDisabledReason   = "disabled after repeated delivery failures"
	failureStoredURLUnusable    = "the stored webhook url cannot be opened"
)

// deliveryQueue is the subset of *notificationrepo.DeliveryRepository the worker needs.
type deliveryQueue interface {
	ClaimDue(ctx context.Context, now time.Time, limit int, minInterval, lease time.Duration) ([]notificationrepo.DueDelivery, error)
	MarkDelivered(ctx context.Context, eventID, destinationID string, status int) error
	MarkRetry(ctx context.Context, eventID, destinationID string, status int, reason string, next time.Time) error
	MarkFailed(ctx context.Context, eventID, destinationID string, status int, reason string, disableAfter int, disabledReason string) (bool, error)
	FailForDisabledDestinations(ctx context.Context) (int64, error)
	DeleteOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}

// DestinationDisabledNotifier tells a destination's owner that it was switched off.
// It is best-effort: a failure is logged by the implementation, never returned.
type DestinationDisabledNotifier interface {
	DestinationDisabled(ctx context.Context, d notificationrepo.Destination)
}

// DeliveryWorkerConfig tunes DeliveryWorker. A zero field takes its default.
type DeliveryWorkerConfig struct {
	BatchSize   int
	Lease       time.Duration
	Interval    time.Duration
	Concurrency int
	// MinInterval is the least time between two sends to one destination.
	MinInterval time.Duration
	// MaxAttempts is how many sends a delivery gets before it is FAILED.
	MaxAttempts int
	// BackoffBase is the wait after the first failed attempt; it doubles each time.
	BackoffBase time.Duration
	// DisableAfter is how many consecutive FAILED deliveries switch a destination off.
	DisableAfter int
	// Retention is how long delivery rows are kept.
	Retention time.Duration
}

func (c DeliveryWorkerConfig) withDefaults() DeliveryWorkerConfig {
	setInt := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	setDur := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	setInt(&c.BatchSize, defaultDeliveryBatchSize)
	setInt(&c.Concurrency, defaultDeliveryConcurrency)
	setInt(&c.MaxAttempts, defaultDeliveryMaxAttempts)
	setInt(&c.DisableAfter, defaultDeliveryDisableAfter)
	setDur(&c.Lease, defaultDeliveryLease)
	setDur(&c.Interval, defaultDeliveryInterval)
	setDur(&c.MinInterval, defaultDeliveryMinInterval)
	setDur(&c.BackoffBase, defaultDeliveryBackoffBase)
	setDur(&c.Retention, defaultDeliveryRetention)
	return c
}

// DeliveryWorker sends the notification_deliveries queue to Slack / Discord webhooks
// (ADR-0135 Decision 6). Delivery is at-least-once: a delivery stays PENDING until a send
// succeeds or is given up on, and a worker that dies mid-send lets the claim lease run out.
// Several replicas can run side by side - ClaimDue hands a delivery to one at a time.
type DeliveryWorker struct {
	queue    deliveryQueue
	keys     SecretKeys
	sender   WebhookSender
	notifier DestinationDisabledNotifier
	cfg      DeliveryWorkerConfig
	logger   *slog.Logger
	now      func() time.Time

	lastCleanup time.Time
}

// NewDeliveryWorker wires a DeliveryWorker. notifier and logger may be nil.
func NewDeliveryWorker(queue deliveryQueue, keys SecretKeys, sender WebhookSender, notifier DestinationDisabledNotifier, cfg DeliveryWorkerConfig, logger *slog.Logger) *DeliveryWorker {
	if queue == nil || keys == nil || sender == nil {
		panic("notification: NewDeliveryWorker requires a queue, keys and a sender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &DeliveryWorker{queue: queue, keys: keys, sender: sender, notifier: notifier, cfg: cfg.withDefaults(), logger: logger, now: time.Now}
}

// Run delivers until ctx is cancelled (returning nil). A full batch means more is probably
// waiting, so it claims again at once; otherwise it waits Interval.
func (w *DeliveryWorker) Run(ctx context.Context) error {
	for {
		claimed, err := w.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			w.logger.ErrorContext(ctx, "notification-worker: delivering to destinations failed", "error", err)
		}
		if err == nil && claimed >= w.cfg.BatchSize && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(w.cfg.Interval):
		}
	}
}

// RunOnce closes the deliveries of disabled destinations, claims one batch and sends each
// delivery, at most Concurrency at a time. It returns how many deliveries it claimed.
func (w *DeliveryWorker) RunOnce(ctx context.Context) (int, error) {
	w.cleanupIfDue(ctx)
	if _, err := w.queue.FailForDisabledDestinations(ctx); err != nil {
		return 0, fmt.Errorf("notification: close deliveries of disabled destinations: %w", err)
	}
	due, err := w.queue.ClaimDue(ctx, w.now(), w.cfg.BatchSize, w.cfg.MinInterval, w.cfg.Lease)
	if err != nil {
		return 0, fmt.Errorf("notification: claim due deliveries: %w", err)
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, w.cfg.Concurrency)
	for _, d := range due {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			w.deliver(ctx, d)
		}()
	}
	wg.Wait()
	return len(due), nil
}

func (w *DeliveryWorker) cleanupIfDue(ctx context.Context) {
	now := w.now()
	if now.Sub(w.lastCleanup) < deliveryCleanupEvery {
		return
	}
	w.lastCleanup = now
	if _, err := w.queue.DeleteOlderThan(ctx, now.Add(-w.cfg.Retention)); err != nil {
		w.logger.WarnContext(ctx, "notification-worker: deleting old deliveries failed", "error", err)
	}
}

func (w *DeliveryWorker) deliver(ctx context.Context, d notificationrepo.DueDelivery) {
	url, err := w.keys.Open(d.Destination.Sealed, aadFor(d.Destination.ID))
	if err != nil {
		// The error can echo what was decrypted, so only a fixed reason is stored or logged.
		w.logger.WarnContext(ctx, "notification-worker: cannot open a destination's webhook url", "destination_id", d.Destination.ID)
		w.fail(ctx, d, 0, failureStoredURLUnusable)
		return
	}
	res := w.sender.Send(ctx, d.Destination.Channel, string(url), deliveryText(d.EventType, d.Severity, d.Payload))
	switch {
	case res.Delivered:
		if err := w.queue.MarkDelivered(ctx, d.EventID, d.Destination.ID, res.HTTPStatus); err != nil {
			w.logger.WarnContext(ctx, "notification-worker: recording a delivery failed, it is sent again after its lease", "event_id", d.EventID, "destination_id", d.Destination.ID, "error", err)
		}
	case isPermanentFailure(res.HTTPStatus) || d.Attempts+1 >= w.cfg.MaxAttempts:
		w.fail(ctx, d, res.HTTPStatus, res.Error)
	default:
		next := w.now().Add(w.retryDelay(d.Attempts+1, res))
		if err := w.queue.MarkRetry(ctx, d.EventID, d.Destination.ID, res.HTTPStatus, res.Error, next); err != nil {
			w.logger.WarnContext(ctx, "notification-worker: scheduling a retry failed, it is sent again after its lease", "event_id", d.EventID, "destination_id", d.Destination.ID, "error", err)
		}
	}
}

func (w *DeliveryWorker) fail(ctx context.Context, d notificationrepo.DueDelivery, status int, reason string) {
	disabled, err := w.queue.MarkFailed(ctx, d.EventID, d.Destination.ID, status, reason, w.cfg.DisableAfter, destinationDisabledReason)
	if err != nil {
		w.logger.WarnContext(ctx, "notification-worker: recording a failed delivery failed, it is sent again after its lease", "event_id", d.EventID, "destination_id", d.Destination.ID, "error", err)
		return
	}
	if disabled && w.notifier != nil {
		w.notifier.DestinationDisabled(ctx, d.Destination)
	}
}

// retryDelay is the wait before the next attempt: the receiver's Retry-After on a 429
// (capped), otherwise BackoffBase doubled for each attempt made so far.
func (w *DeliveryWorker) retryDelay(attempts int, res SendResult) time.Duration {
	if res.HTTPStatus == http.StatusTooManyRequests && res.RetryAfter > 0 {
		return min(res.RetryAfter, maxRetryAfter)
	}
	return w.cfg.BackoffBase << (attempts - 1)
}

// isPermanentFailure reports an HTTP status that retrying cannot fix: the webhook was
// revoked or is not allowed (4xx), except the two that mean "try again later".
func isPermanentFailure(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}

// deliveryText builds the message from the event type, severity and the payload's title and
// message (ADR-0135 Decision 7). A payload that is not a JSON object is ignored.
func deliveryText(eventType, severity, payload string) string {
	var p struct {
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal([]byte(payload), &p)
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s", severity, eventType)
	for _, line := range []string{p.Title, p.Message} {
		if line != "" {
			b.WriteString("\n" + line)
		}
	}
	return b.String()
}
