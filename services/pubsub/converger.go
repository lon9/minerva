package pubsub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/natsaccount"
)

const (
	stateActive   = "ACTIVE"
	stateDeleting = "DELETING"

	kindAccount      = "account"
	kindTopic        = "topic"
	kindSubscription = "subscription"

	defaultResync      = 5 * time.Minute
	defaultLease       = 2 * time.Minute
	defaultItemTimeout = 30 * time.Second
	defaultBatchSize   = 20
	// defaultConcurrency rows of a batch are converged at once. Every row waits
	// mostly on round trips to Postgres and the Tenant NATS cluster, so a
	// sequential pass is bound by latency rather than by CPU.
	defaultConcurrency = 8
	defaultPollEvery   = 2 * time.Second

	// maxFailureReason bounds what is stored (and later shown) as a failure reason.
	maxFailureReason = 500
)

// AccountStore is the slice of pubsubrepo.AccountRepository the Converger uses.
type AccountStore interface {
	LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]pubsubrepo.Account, error)
	Get(ctx context.Context, projectID string) (pubsubrepo.Account, error)
	Converged(ctx context.Context, projectID string, version int64, signedBy string, resync time.Duration) error
	RecordFailure(ctx context.Context, projectID, reason string) error
}

// TopicStore is the slice of pubsubrepo.TopicRepository the Converger uses.
type TopicStore interface {
	LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]pubsubrepo.Topic, error)
	Get(ctx context.Context, projectID, id string) (pubsubrepo.Topic, error)
	Converged(ctx context.Context, id, observed string, resync time.Duration) (bool, error)
	RecordFailure(ctx context.Context, id, reason string) error
}

// SubscriptionStore is the slice of pubsubrepo.SubscriptionRepository the Converger uses.
type SubscriptionStore interface {
	LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]pubsubrepo.Subscription, error)
	Converged(ctx context.Context, id, observed string, resync time.Duration) (bool, error)
	RecordFailure(ctx context.Context, id, reason string) error
}

// RevocationStore is the slice of pubsubrepo.RevocationRepository the Converger uses.
type RevocationStore interface {
	List(ctx context.Context, projectID string) ([]pubsubrepo.Revocation, error)
}

// LimitsProvider resolves the Account caps of a Project (derived from
// project_quotas; pubsub-service-design.md 4).
type LimitsProvider interface {
	LimitsFor(ctx context.Context, projectID string) (natsaccount.AccountLimits, error)
}

// StaticLimits gives every Project the same caps.
type StaticLimits natsaccount.AccountLimits

// LimitsFor implements LimitsProvider.
func (s StaticLimits) LimitsFor(context.Context, string) (natsaccount.AccountLimits, error) {
	return natsaccount.AccountLimits(s), nil
}

// ConvergerConfig wires a Converger. Zero durations and sizes take defaults.
type ConvergerConfig struct {
	Accounts      AccountStore
	Topics        TopicStore
	Subscriptions SubscriptionStore
	Revocations   RevocationStore
	Backend       Backend
	Signer        natsaccount.Signer
	Limits        LimitsProvider
	// Metrics is optional; nil discards. It is called from several goroutines.
	Metrics Metrics

	// Resync is how long a converged row waits before it is re-applied, which
	// is what repairs drift in NATS.
	Resync time.Duration
	// Lease is how long a worker owns a row it picked up. It should comfortably
	// exceed BatchSize / Concurrency * ItemTimeout so a slow batch is not stolen.
	Lease time.Duration
	// ItemTimeout bounds the work on one row.
	ItemTimeout time.Duration
	BatchSize   int
	// Concurrency is how many rows of a batch are converged at once. Rows of one
	// kind are independent; the kinds still run in order.
	Concurrency int
	Now         func() time.Time
}

// RunStats summarizes one RunOnce.
type RunStats struct {
	// Handled is the number of rows picked up; Failed those of them that failed.
	Handled int
	Failed  int
}

// Converger drives the rows of Postgres (the source of truth) and the Tenant
// NATS cluster to agreement: Account JWTs first, then Streams, then Consumers.
// Any number of replicas may run it; rows are leased with SKIP LOCKED.
type Converger struct {
	cfg ConvergerConfig
}

// NewConverger returns a Converger with defaults applied.
func NewConverger(cfg ConvergerConfig) *Converger {
	if cfg.Resync <= 0 {
		cfg.Resync = defaultResync
	}
	if cfg.Lease <= 0 {
		cfg.Lease = defaultLease
	}
	if cfg.ItemTimeout <= 0 {
		cfg.ItemTimeout = defaultItemTimeout
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = defaultConcurrency
	}
	if cfg.Metrics == nil {
		cfg.Metrics = nopMetrics{}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Converger{cfg: cfg}
}

// Run calls RunOnce until ctx is cancelled, sleeping only when a pass found
// nothing to do.
func (c *Converger) Run(ctx context.Context) {
	for ctx.Err() == nil {
		stats, err := c.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("pubsub convergence pass failed", "error", err)
		}
		if stats.Handled > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(defaultPollEvery):
		}
	}
}

// RunOnce converges one batch each of Accounts, Topics and Subscriptions, in
// that order so a new Project's Account is ACTIVE before its Topics are tried.
// The rows of one batch are converged concurrently. Per-row failures are
// recorded on the row and counted in the stats; the returned error is only for
// failing to read the work queue.
func (c *Converger) RunOnce(ctx context.Context) (RunStats, error) {
	var tally tally

	accounts, err := c.cfg.Accounts.LeaseDue(ctx, c.cfg.BatchSize, c.cfg.Lease)
	if err != nil {
		return tally.stats(), err
	}
	forEach(c.cfg.Concurrency, accounts, func(a pubsubrepo.Account) {
		c.handle(ctx, &tally, kindAccount, a.ProjectID,
			func(ctx context.Context) error { return c.convergeAccount(ctx, a) },
			func(ctx context.Context, reason string) error {
				return c.cfg.Accounts.RecordFailure(ctx, a.ProjectID, reason)
			})
	})

	topics, err := c.cfg.Topics.LeaseDue(ctx, c.cfg.BatchSize, c.cfg.Lease)
	if err != nil {
		return tally.stats(), err
	}
	forEach(c.cfg.Concurrency, topics, func(t pubsubrepo.Topic) {
		c.handle(ctx, &tally, kindTopic, t.ID,
			func(ctx context.Context) error { return c.convergeTopic(ctx, t) },
			func(ctx context.Context, reason string) error { return c.cfg.Topics.RecordFailure(ctx, t.ID, reason) })
	})

	subs, err := c.cfg.Subscriptions.LeaseDue(ctx, c.cfg.BatchSize, c.cfg.Lease)
	if err != nil {
		return tally.stats(), err
	}
	forEach(c.cfg.Concurrency, subs, func(s pubsubrepo.Subscription) {
		c.handle(ctx, &tally, kindSubscription, s.ID,
			func(ctx context.Context) error { return c.convergeSubscription(ctx, s) },
			func(ctx context.Context, reason string) error {
				return c.cfg.Subscriptions.RecordFailure(ctx, s.ID, reason)
			})
	})
	return tally.stats(), nil
}

// tally counts a pass's rows from several goroutines.
type tally struct {
	handled atomic.Int64
	failed  atomic.Int64
}

func (t *tally) stats() RunStats {
	return RunStats{Handled: int(t.handled.Load()), Failed: int(t.failed.Load())}
}

// forEach calls fn for every item, at most limit at a time, and returns once
// all of them have finished.
func forEach[T any](limit int, items []T, fn func(T)) {
	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for _, item := range items {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(item)
		})
	}
	wg.Wait()
}

// handle runs one row's convergence under the item timeout and records a
// failure on the row. A failure caused by shutdown is not recorded: it would
// back the row off for nothing.
func (c *Converger) handle(ctx context.Context, t *tally, kind, id string,
	converge func(context.Context) error, fail func(context.Context, string) error) {
	t.handled.Add(1)
	itemCtx, cancel := context.WithTimeout(ctx, c.cfg.ItemTimeout)
	defer cancel()
	started := c.cfg.Now()
	err := converge(itemCtx)
	if err == nil {
		c.cfg.Metrics.Convergence(ctx, kind, resultSuccess, c.cfg.Now().Sub(started))
		return
	}
	t.failed.Add(1)
	if ctx.Err() != nil {
		return
	}
	c.cfg.Metrics.Convergence(ctx, kind, resultFailure, c.cfg.Now().Sub(started))
	slog.Warn("pubsub convergence failed", "kind", kind, "id", id, "error", err)
	if ferr := fail(ctx, truncate(err.Error(), maxFailureReason)); ferr != nil {
		slog.Error("pubsub could not record convergence failure", "kind", kind, "id", id, "error", ferr)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (c *Converger) convergeAccount(ctx context.Context, a pubsubrepo.Account) error {
	if a.State == stateDeleting {
		// Account teardown belongs to project deletion (OnProjectDeleted).
		return nil
	}
	signingPub, err := c.cfg.Signer.SigningPublicKey(ctx, a.SigningKeyRef)
	if err != nil {
		return err
	}
	revocations, err := c.cfg.Revocations.List(ctx, a.ProjectID)
	if err != nil {
		return err
	}
	limits, err := c.cfg.Limits.LimitsFor(ctx, a.ProjectID)
	if err != nil {
		return err
	}
	revoked := make(map[string]time.Time, len(revocations))
	for _, r := range revocations {
		revoked[r.UserPublicKey] = r.RevokedAt
	}
	token, err := natsaccount.EncodeAccountJWT(ctx, c.cfg.Signer, natsaccount.AccountSpec{
		Name:        a.ProjectID,
		PublicKey:   a.AccountPublicKey,
		SigningKeys: []string{signingPub},
		Limits:      limits,
		Revocations: revoked,
		Suspended:   a.SuspendedAt != nil,
	}, c.cfg.Now())
	if err != nil {
		return err
	}
	if err := c.cfg.Backend.PushAccountJWT(ctx, a.AccountPublicKey, token); err != nil {
		return err
	}
	return c.cfg.Accounts.Converged(ctx, a.ProjectID, a.JWTVersion, c.cfg.Signer.OperatorPublicKey(), c.cfg.Resync)
}

func accountRef(a pubsubrepo.Account) AccountRef {
	return AccountRef{PublicKey: a.AccountPublicKey, SigningKeyRef: a.SigningKeyRef}
}

// activeAccount returns the Account once its JWT is in the cluster; before that
// no Stream or Consumer can be created in it.
func (c *Converger) activeAccount(ctx context.Context, projectID string) (pubsubrepo.Account, error) {
	a, err := c.cfg.Accounts.Get(ctx, projectID)
	if errors.Is(err, pubsubrepo.ErrNotFound) {
		return a, errors.New("the project has no NATS account")
	}
	if err != nil {
		return a, err
	}
	if a.State != stateActive {
		return a, fmt.Errorf("the project's NATS account is %s, waiting for it to become ACTIVE", a.State)
	}
	return a, nil
}

func (c *Converger) convergeTopic(ctx context.Context, t pubsubrepo.Topic) error {
	if t.State == stateDeleting {
		a, err := c.cfg.Accounts.Get(ctx, t.ProjectID)
		switch {
		case errors.Is(err, pubsubrepo.ErrNotFound):
			// No Account, so no Stream to delete.
		case err != nil:
			return err
		default:
			if err := c.cfg.Backend.DeleteStream(ctx, accountRef(a), t.Name); err != nil {
				return err
			}
		}
	} else {
		a, err := c.activeAccount(ctx, t.ProjectID)
		if err != nil {
			return err
		}
		changed, err := c.cfg.Backend.EnsureStream(ctx, accountRef(a), StreamSpec{
			Name:       t.Name,
			MaxAge:     time.Duration(t.RetentionSeconds) * time.Second,
			MaxBytes:   t.MaxBytes,
			MaxMsgSize: t.MaxMsgBytes,
		})
		if err != nil {
			return err
		}
		if changed && t.State == stateActive {
			c.cfg.Metrics.Drift(ctx, kindTopic)
		}
	}
	_, err := c.cfg.Topics.Converged(ctx, t.ID, t.State, c.cfg.Resync)
	return err
}

func (c *Converger) convergeSubscription(ctx context.Context, s pubsubrepo.Subscription) error {
	topic, topicErr := c.cfg.Topics.Get(ctx, s.ProjectID, s.TopicID)
	if topicErr != nil && !errors.Is(topicErr, pubsubrepo.ErrNotFound) {
		return topicErr
	}
	if s.State == stateDeleting {
		a, err := c.cfg.Accounts.Get(ctx, s.ProjectID)
		if err != nil && !errors.Is(err, pubsubrepo.ErrNotFound) {
			return err
		}
		// A missing Topic or Account means the Stream, and with it the Consumer, is gone.
		if topicErr == nil && err == nil {
			if err := c.cfg.Backend.DeleteConsumer(ctx, accountRef(a), topic.Name, s.Name); err != nil {
				return err
			}
		}
	} else {
		if topicErr != nil {
			return errors.New("the subscription's topic does not exist")
		}
		a, err := c.activeAccount(ctx, s.ProjectID)
		if err != nil {
			return err
		}
		changed, err := c.cfg.Backend.EnsureConsumer(ctx, accountRef(a), ConsumerSpec{
			Stream:     topic.Name,
			Name:       s.Name,
			AckWait:    time.Duration(s.AckWaitSeconds) * time.Second,
			MaxDeliver: int(s.MaxDeliver),
			DeliverNew: s.StartFrom == "NEW",
		})
		if err != nil {
			return err
		}
		if changed && s.State == stateActive {
			c.cfg.Metrics.Drift(ctx, kindSubscription)
		}
	}
	_, err := c.cfg.Subscriptions.Converged(ctx, s.ID, s.State, c.cfg.Resync)
	return err
}
