package pubsub

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/lon9/minerva/pkg/natsaccount"
)

var _ MessageStore = (*NATSBackend)(nil)

// peekMaxWait bounds a peek that reaches the end of the Stream: the ordered
// Consumer answers a short batch only after this wait.
const peekMaxWait = time.Second

// PublishMessage implements MessageStore.
func (b *NATSBackend) PublishMessage(ctx context.Context, acct AccountRef, topic string, data []byte, headers map[string]string) (uint64, error) {
	if err := natsaccount.ValidateName(topic); err != nil {
		return 0, err
	}
	// One bound for the connection and the publish: a caller's own deadline is often 30s.
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return 0, err
	}
	msg := &nats.Msg{Subject: natsaccount.StreamSubject(topic), Data: data}
	if len(headers) > 0 {
		msg.Header = nats.Header{}
		for k, v := range headers {
			msg.Header.Set(k, v)
		}
	}
	ack, err := js.PublishMsg(ctx, msg)
	if err != nil {
		return 0, fmt.Errorf("pubsub: publish to %s: %w", topic, err)
	}
	return ack.Sequence, nil
}

// PeekMessages implements MessageStore with an ordered (ephemeral, unacked)
// Consumer, so Subscriptions' delivery state is untouched.
func (b *NATSBackend) PeekMessages(ctx context.Context, acct AccountRef, topic string, startSequence uint64, limit int) ([]Message, error) {
	if err := natsaccount.ValidateName(topic); err != nil {
		return nil, err
	}
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	cfg := jetstream.OrderedConsumerConfig{FilterSubjects: []string{natsaccount.StreamSubject(topic)}}
	if startSequence > 0 {
		cfg.DeliverPolicy = jetstream.DeliverByStartSequencePolicy
		cfg.OptStartSeq = startSequence
	}
	consumer, err := js.OrderedConsumer(ctx, topic, cfg)
	if err != nil {
		return nil, fmt.Errorf("pubsub: peek %s: %w", topic, err)
	}
	batch, err := consumer.Fetch(limit, jetstream.FetchMaxWait(peekMaxWait))
	if err != nil {
		return nil, fmt.Errorf("pubsub: peek %s: %w", topic, err)
	}
	out := make([]Message, 0, limit)
	for msg := range batch.Messages() {
		meta, err := msg.Metadata()
		if err != nil {
			return nil, fmt.Errorf("pubsub: peek %s: message metadata: %w", topic, err)
		}
		out = append(out, Message{
			Sequence:    meta.Sequence.Stream,
			Data:        msg.Data(),
			Headers:     flattenHeaders(msg.Headers()),
			PublishedAt: meta.Timestamp,
		})
	}
	if err := batch.Error(); err != nil && !errors.Is(err, nats.ErrTimeout) {
		return nil, fmt.Errorf("pubsub: peek %s: %w", topic, err)
	}
	return out, nil
}

// ConsumerAckFloor implements MessageStore.
func (b *NATSBackend) ConsumerAckFloor(ctx context.Context, acct AccountRef, topic, consumer string) (uint64, error) {
	if err := natsaccount.ValidateName(topic); err != nil {
		return 0, err
	}
	if err := natsaccount.ValidateName(consumer); err != nil {
		return 0, err
	}
	js, err := b.jetstreamFor(ctx, acct)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	c, err := js.Consumer(ctx, topic, consumer)
	if err != nil {
		return 0, fmt.Errorf("pubsub: get consumer %s/%s: %w", topic, consumer, err)
	}
	info, err := c.Info(ctx)
	if err != nil {
		return 0, fmt.Errorf("pubsub: consumer info %s/%s: %w", topic, consumer, err)
	}
	return info.AckFloor.Stream, nil
}

// flattenHeaders keeps the first value of each header; the Console edits
// single-valued headers.
func flattenHeaders(h nats.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}
