package pubsub

import (
	"context"
	"time"
)

// Message is one retained Topic message as the Console shows it.
type Message struct {
	Sequence    uint64
	Data        []byte
	Headers     map[string]string
	PublishedAt time.Time
}

// MessageStore is the Tenant NATS surface behind the Console's publish test and
// peek. The data plane stays the NATS connection of an issued credential
// (ADR-0046); these calls exist so a person can check a Topic from the Console
// without minting a credential and holding a NATS client.
type MessageStore interface {
	// PublishMessage appends a message to the Topic's Stream and returns its
	// Stream sequence.
	PublishMessage(ctx context.Context, acct AccountRef, topic string, data []byte, headers map[string]string) (uint64, error)
	// PeekMessages reads up to limit retained messages from startSequence on,
	// without creating a durable Consumer or touching any Subscription's progress.
	PeekMessages(ctx context.Context, acct AccountRef, topic string, startSequence uint64, limit int) ([]Message, error)
	// ConsumerAckFloor returns the Stream sequence up to which the Subscription's
	// Consumer has acknowledged everything (0 when nothing is acknowledged).
	ConsumerAckFloor(ctx context.Context, acct AccountRef, topic, consumer string) (uint64, error)
}

const (
	// DefaultPeekLimit and MaxPeekLimit bound one PeekMessages call; messages
	// can be up to the Topic's max_msg_bytes each.
	DefaultPeekLimit = 20
	MaxPeekLimit     = 100

	// maxPublishHeaders bounds the headers of one Console-published message.
	maxPublishHeaders = 16
)

// PublishInput is the Console's test publish. Headers use NATS header names;
// "Nats-*" is reserved for the platform.
type PublishInput struct {
	ProjectID string
	TopicID   string
	Data      []byte
	Headers   map[string]string
	// RequestID makes the publish safe to retry within the Stream's duplicate window.
	// Empty means no retry protection.
	RequestID string
}

// PeekInput selects retained messages to look at. With a SubscriptionID (which
// must belong to the Topic) and no StartSequence, the peek starts right after
// the Subscription's acknowledged position, so it shows what is still pending.
type PeekInput struct {
	ProjectID      string
	TopicID        string
	SubscriptionID string
	StartSequence  uint64
	Limit          int
}

// PeekResult is what a peek found. AckFloor is the Subscription's acknowledged
// Stream sequence, 0 when no Subscription was given.
type PeekResult struct {
	Messages []Message
	AckFloor uint64
}
