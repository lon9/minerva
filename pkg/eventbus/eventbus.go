// Package eventbus is the thin NATS JetStream layer services use for
// asynchronous platform events (ADR-0090). NATS types stay inside this
// package (ADR-0045 Decision 7): callers see subjects, message IDs and bytes.
//
// Delivery follows ADR-0045 Decision 2: publishers wait for the PubAck and set
// Nats-Msg-Id; consumers are durable with explicit acks, and a message is
// acknowledged (double ack) only after the handler succeeded.
package eventbus

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/metric"
)

const (
	defaultRetryDelay     = 5 * time.Second
	defaultReplicas       = 1
	defaultMaxDeliver     = 10
	defaultAckWait        = 30 * time.Second
	defaultRequestTimeout = 3 * time.Second
	stopTimeout           = 5 * time.Second
	// setupTimeout bounds stream and consumer creation. These run once at
	// startup and wait on an fsync (sync_interval: always, ADR-0045), which can
	// take several seconds on a loaded dev machine, so they get more than
	// defaultRequestTimeout.
	setupTimeout = 30 * time.Second
)

// StreamSpec declares a stream. MaxMsgsPerSubject=1 makes it a last-value
// snapshot (ADR-0090 Decision 2). MaxBytes is required by ADR-0045: a stream
// without a retention limit can fill the disk and stop the whole server.
type StreamSpec struct {
	Name              string
	Subjects          []string
	MaxMsgsPerSubject int64
	MaxBytes          int64
}

// Handler processes one delivered message. Returning nil acknowledges it; an
// error asks for redelivery after the retry delay. Handlers must be idempotent.
type Handler func(ctx context.Context, subject string, data []byte) error

type config struct {
	retryDelay time.Duration
	replicas   int
	maxDeliver int
	meter      metric.Meter
}

// Option configures a Bus.
type Option func(*config)

// WithRetryDelay sets how long a failed message waits before redelivery.
func WithRetryDelay(d time.Duration) Option { return func(c *config) { c.retryDelay = d } }

// WithMaxDeliver sets how many times a message is delivered to a consumer
// before JetStream stops redelivering it (default 10). A message whose last
// delivery fails is counted in minerva.eventbus.consumer.delivery_exhausted.
func WithMaxDeliver(n int) Option { return func(c *config) { c.maxDeliver = n } }

// WithReplicas sets the replica count of streams this Bus ensures (R3 in
// production, ADR-0045 Decision 2; 1 for a single dev node).
func WithReplicas(n int) Option { return func(c *config) { c.replicas = n } }

// WithMeter makes every Subscribe report its consumer's lag (pending,
// ack_pending, redelivered, last_ack_timestamp) on meter. Without it nothing
// is reported.
func WithMeter(meter metric.Meter) Option { return func(c *config) { c.meter = meter } }

// Bus is a connection to NATS JetStream.
type Bus struct {
	nc     *nats.Conn
	js     jetstream.JetStream
	cfg    config
	gauges *consumerGauges

	exhausted exhaustedCounter
}

// Connect dials url and prepares JetStream. The connection reconnects
// indefinitely, so a NATS restart does not need a service restart.
func Connect(url string, opts ...Option) (*Bus, error) {
	cfg := config{retryDelay: defaultRetryDelay, replicas: defaultReplicas, maxDeliver: defaultMaxDeliver}
	for _, opt := range opts {
		opt(&cfg)
	}
	var gauges *consumerGauges
	if cfg.meter != nil {
		var err error
		if gauges, err = newConsumerGauges(cfg.meter); err != nil {
			return nil, err
		}
	}
	var exhausted exhaustedCounter
	if cfg.meter != nil {
		var err error
		if exhausted, err = newExhaustedCounter(cfg.meter); err != nil {
			return nil, err
		}
	}
	nc, err := nats.Connect(url, nats.MaxReconnects(-1))
	if err != nil {
		return nil, fmt.Errorf("eventbus: connect %s: %w", url, err)
	}
	js, err := jetstream.New(nc, jetstream.WithDefaultTimeout(defaultRequestTimeout))
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("eventbus: init jetstream: %w", err)
	}
	return &Bus{nc: nc, js: js, cfg: cfg, gauges: gauges, exhausted: exhausted}, nil
}

// Close closes the connection.
func (b *Bus) Close() { b.nc.Close() }

// EnsureStream idempotently creates or updates the stream (file storage).
func (b *Bus) EnsureStream(ctx context.Context, spec StreamSpec) error {
	if spec.MaxBytes <= 0 {
		return fmt.Errorf("eventbus: stream %s: MaxBytes is required (ADR-0045: every stream needs a retention limit)", spec.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	_, err := b.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:              spec.Name,
		Subjects:          spec.Subjects,
		Storage:           jetstream.FileStorage,
		Retention:         jetstream.LimitsPolicy,
		MaxMsgsPerSubject: spec.MaxMsgsPerSubject,
		MaxBytes:          spec.MaxBytes,
		Replicas:          b.cfg.replicas,
	})
	if err != nil {
		return fmt.Errorf("eventbus: ensure stream %s: %w", spec.Name, err)
	}
	return nil
}

// Publish sends data to subject and waits for the PubAck. msgID is set as
// Nats-Msg-Id so a retried publish of the same row is deduplicated; it fails
// if no stream stores the subject.
func (b *Bus) Publish(ctx context.Context, subject, msgID string, data []byte) error {
	if _, err := b.js.Publish(ctx, subject, data, jetstream.WithMsgID(msgID)); err != nil {
		return fmt.Errorf("eventbus: publish %s: %w", subject, err)
	}
	return nil
}

// Subscribe attaches handler to a durable consumer on stream, filtered to
// filterSubject. Deliveries are acknowledged only after the handler returns
// nil. The returned stop drains in-flight messages before returning, so a
// message that was handled is acknowledged before the consumer detaches.
func (b *Bus) Subscribe(ctx context.Context, stream, durable, filterSubject string, handler Handler) (stop func(), err error) {
	setupCtx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	consumer, err := b.js.CreateOrUpdateConsumer(setupCtx, stream, jetstream.ConsumerConfig{
		Durable:       durable,
		FilterSubject: filterSubject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		MaxDeliver:    b.cfg.maxDeliver,
		AckWait:       defaultAckWait,
	})
	if err != nil {
		return nil, fmt.Errorf("eventbus: consumer %s on %s: %w", durable, stream, err)
	}
	b.exhausted.add(ctx, stream, durable, 0)
	consume, err := consumer.Consume(func(msg jetstream.Msg) {
		if err := handler(ctx, msg.Subject(), msg.Data()); err != nil {
			if meta, merr := msg.Metadata(); merr == nil && meta.NumDelivered >= uint64(b.cfg.maxDeliver) {
				// The last allowed delivery failed: the message is not
				// redelivered again, so this consumer has lost the event.
				b.exhausted.add(ctx, stream, durable, 1)
			}
			_ = msg.NakWithDelay(b.cfg.retryDelay)
			return
		}
		ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultRequestTimeout)
		defer cancel()
		_ = msg.DoubleAck(ackCtx)
	})
	if err != nil {
		return nil, fmt.Errorf("eventbus: consume %s: %w", durable, err)
	}
	unobserve := func() {}
	if b.gauges != nil {
		if unobserve, err = b.gauges.observe(stream, durable, consumer); err != nil {
			consume.Stop()
			return nil, err
		}
	}
	return func() {
		unobserve()
		consume.Drain()
		select {
		case <-consume.Closed():
		case <-time.After(stopTimeout):
		}
	}, nil
}
