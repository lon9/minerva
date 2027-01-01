// Package pubsub implements PubSub Service: the convergence loop that realizes
// the Topics and Subscriptions claimed in Postgres as JetStream Streams and
// Consumers in per-Project NATS Accounts (ADR-0106).
package pubsub

import (
	"context"
	"time"
)

// AccountRef identifies a Project's NATS Account and the key that signs its
// users, which is how the backend obtains an admin connection to it.
type AccountRef struct {
	PublicKey     string
	SigningKeyRef string
}

// StreamSpec is the desired state of a Topic's Stream. The subject is derived
// from the name (natsaccount.StreamSubject); retention, storage and discard
// policy are fixed by the platform (pubsub-service-design.md 4).
type StreamSpec struct {
	Name       string
	MaxAge     time.Duration
	MaxBytes   int64
	MaxMsgSize int64
}

// ConsumerSpec is the desired state of a Subscription's durable pull Consumer.
type ConsumerSpec struct {
	Stream  string
	Name    string
	AckWait time.Duration
	// MaxDeliver is the delivery attempt limit.
	MaxDeliver int
	// DeliverNew starts the Consumer at messages published after its creation;
	// otherwise it starts at the oldest retained message.
	DeliverNew bool
}

// Backend is the Tenant NATS cluster surface the convergence loop needs. Every
// method is idempotent: ensuring something that exists and matches, or deleting
// something already gone, succeeds. Ensure also repairs drift (a Stream or
// Consumer edited or lost behind the service's back).
type Backend interface {
	// PushAccountJWT stores the Account JWT in the cluster's resolver.
	PushAccountJWT(ctx context.Context, accountPublicKey, accountJWT string) error
	// DeleteAccount removes the Account from the cluster's resolver, which drops
	// its connections and refuses new ones. A missing Account is already deleted.
	// Streams and Consumers should be deleted first.
	DeleteAccount(ctx context.Context, accountPublicKey string) error
	// EnsureStream and EnsureConsumer report whether they created or modified
	// anything; for an object that already existed that is drift.
	EnsureStream(ctx context.Context, acct AccountRef, spec StreamSpec) (changed bool, err error)
	DeleteStream(ctx context.Context, acct AccountRef, name string) error
	EnsureConsumer(ctx context.Context, acct AccountRef, spec ConsumerSpec) (changed bool, err error)
	// DeleteConsumer treats a missing Stream as already converged.
	DeleteConsumer(ctx context.Context, acct AccountRef, stream, name string) error
}
