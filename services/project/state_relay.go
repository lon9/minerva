package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/projectstate"
)

const (
	// relayBatchSize bounds how many changed Projects one Relay pass publishes.
	relayBatchSize = 200

	// StateRelayInterval is how often unpublished state changes are relayed.
	StateRelayInterval = 5 * time.Second
	// StateReconcileInterval is how often every non-ACTIVE Project's state is
	// republished, guarding against broker-side loss (ADR-0090 Decision 3).
	StateReconcileInterval = time.Hour
)

// stateStore is the subset of *projectrepo.ProjectRepository the relay needs.
type stateStore interface {
	ListUnpublished(ctx context.Context, limit int) ([]projectrepo.Project, error)
	MarkPublished(ctx context.Context, id string, version int64) error
	ListStateChanged(ctx context.Context) ([]projectrepo.Project, error)
}

// StatePublisher sends one Project state event to the event bus (ADR-0090),
// hiding the bus behind a domain method.
type StatePublisher interface {
	PublishState(ctx context.Context, ev projectstate.Event) error
}

// StatePublisherFunc adapts a function to StatePublisher.
type StatePublisherFunc func(ctx context.Context, ev projectstate.Event) error

func (f StatePublisherFunc) PublishState(ctx context.Context, ev projectstate.Event) error {
	return f(ctx, ev)
}

// StateRelay publishes Project lifecycle state to the event bus (ADR-0090
// Decision 3). Project rows carry state_version and published_version, so a
// transition and its "to publish" marker are one atomic UPDATE (an outbox with
// no extra table): Relay publishes every Project whose state_version is ahead
// of published_version and then marks that version; Reconcile republishes every
// non-ACTIVE Project regardless, so a message lost inside the broker heals.
type StateRelay struct {
	store     stateStore
	publisher StatePublisher
}

func NewStateRelay(store stateStore, publisher StatePublisher) *StateRelay {
	return &StateRelay{store: store, publisher: publisher}
}

// Relay publishes unpublished state changes. A Project whose publish fails is
// left unmarked and retried on the next call; the others are unaffected.
func (r *StateRelay) Relay(ctx context.Context) error {
	changed, err := r.store.ListUnpublished(ctx, relayBatchSize)
	if err != nil {
		return fmt.Errorf("project: list unpublished states: %w", err)
	}
	var errs []error
	for _, p := range changed {
		if err := r.publisher.PublishState(ctx, stateEvent(p)); err != nil {
			errs = append(errs, fmt.Errorf("project: publish state of %s: %w", p.ID, err))
			continue
		}
		if err := r.store.MarkPublished(ctx, p.ID, p.StateVersion); err != nil {
			errs = append(errs, fmt.Errorf("project: mark %s published: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Reconcile republishes the current state of every non-ACTIVE Project. It
// does not touch the published bookkeeping: consumers dedupe by state_version.
func (r *StateRelay) Reconcile(ctx context.Context) error {
	projects, err := r.store.ListStateChanged(ctx)
	if err != nil {
		return fmt.Errorf("project: list non-active projects: %w", err)
	}
	var errs []error
	for _, p := range projects {
		if err := r.publisher.PublishState(ctx, stateEvent(p)); err != nil {
			errs = append(errs, fmt.Errorf("project: republish state of %s: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Run relays every relayEvery and reconciles every reconcileEvery until ctx is
// cancelled. Failures are logged and retried on the next tick. A nil logger
// uses slog.Default().
func (r *StateRelay) Run(ctx context.Context, relayEvery, reconcileEvery time.Duration, logger *slog.Logger) {
	runRelayLoop(ctx, relayEvery, reconcileEvery, logger, "project state", r.Relay, r.Reconcile)
}

func stateEvent(p projectrepo.Project) projectstate.Event {
	return projectstate.Event{
		ProjectID:  p.ID,
		State:      projectstate.State(p.State),
		Version:    p.StateVersion,
		OccurredAt: p.UpdatedAt,
	}
}
