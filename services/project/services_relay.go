package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/projectservices"
)

// servicesStore is the subset of *projectrepo.ServiceEnablementRepository the
// services relay needs.
type servicesStore interface {
	ListUnpublishedServices(ctx context.Context, limit int) ([]projectrepo.ServicesSnapshot, error)
	MarkServicesPublished(ctx context.Context, projectID string, version int64) error
	ListServicesChanged(ctx context.Context) ([]projectrepo.ServicesSnapshot, error)
}

// ServicesPublisher sends one Project enabled-services event to the event bus
// (ADR-0100), hiding the bus behind a domain method.
type ServicesPublisher interface {
	PublishServices(ctx context.Context, ev projectservices.Event) error
}

// ServicesPublisherFunc adapts a function to ServicesPublisher.
type ServicesPublisherFunc func(ctx context.Context, ev projectservices.Event) error

func (f ServicesPublisherFunc) PublishServices(ctx context.Context, ev projectservices.Event) error {
	return f(ctx, ev)
}

// ServicesRelay publishes each Project's enabled services to the event bus
// (ADR-0100 Decision 2), the same shape as StateRelay: projects carry
// services_version and services_published_version, so an enable/disable and
// its "to publish" marker are one atomic statement (an outbox with no extra
// table). Relay publishes the whole current set of every Project whose
// services_version is ahead of services_published_version, then marks that
// version; Reconcile republishes every Project that has a service enabled
// regardless, so a message lost inside the broker heals.
type ServicesRelay struct {
	store     servicesStore
	publisher ServicesPublisher
	now       func() time.Time
}

// ServicesRelayOption configures optional ServicesRelay collaborators.
type ServicesRelayOption func(*ServicesRelay)

// WithServicesRelayClock overrides the clock that stamps events (time.Now by
// default), so tests can control OccurredAt.
func WithServicesRelayClock(now func() time.Time) ServicesRelayOption {
	return func(r *ServicesRelay) { r.now = now }
}

func NewServicesRelay(store servicesStore, publisher ServicesPublisher, opts ...ServicesRelayOption) *ServicesRelay {
	r := &ServicesRelay{store: store, publisher: publisher, now: time.Now}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Relay publishes unpublished changes. A Project whose publish fails is left
// unmarked and retried on the next call; the others are unaffected.
func (r *ServicesRelay) Relay(ctx context.Context) error {
	changed, err := r.store.ListUnpublishedServices(ctx, relayBatchSize)
	if err != nil {
		return fmt.Errorf("project: list unpublished services: %w", err)
	}
	var errs []error
	for _, s := range changed {
		if err := r.publisher.PublishServices(ctx, r.event(s)); err != nil {
			errs = append(errs, fmt.Errorf("project: publish services of %s: %w", s.ProjectID, err))
			continue
		}
		if err := r.store.MarkServicesPublished(ctx, s.ProjectID, s.Version); err != nil {
			errs = append(errs, fmt.Errorf("project: mark services of %s published: %w", s.ProjectID, err))
		}
	}
	return errors.Join(errs...)
}

// Reconcile republishes the current enabled services of every Project that has
// one. It does not touch the published bookkeeping: consumers dedupe by
// version.
func (r *ServicesRelay) Reconcile(ctx context.Context) error {
	snapshots, err := r.store.ListServicesChanged(ctx)
	if err != nil {
		return fmt.Errorf("project: list projects with services: %w", err)
	}
	var errs []error
	for _, s := range snapshots {
		if err := r.publisher.PublishServices(ctx, r.event(s)); err != nil {
			errs = append(errs, fmt.Errorf("project: republish services of %s: %w", s.ProjectID, err))
		}
	}
	return errors.Join(errs...)
}

// Run reconciles once at startup, then relays every relayEvery and reconciles
// every reconcileEvery until ctx is cancelled. The startup pass publishes the
// enabled services that predate services_version (a deploy of this change, or a
// restored database) without waiting a reconcile interval: until IAM hears about
// them, their OPT_IN services are masked (ADR-0100). A nil logger uses
// slog.Default().
func (r *ServicesRelay) Run(ctx context.Context, relayEvery, reconcileEvery time.Duration, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := r.Reconcile(ctx); err != nil && ctx.Err() == nil {
		logger.Error("project services startup reconcile failed", "error", err)
	}
	runRelayLoop(ctx, relayEvery, reconcileEvery, logger, "project services", r.Relay, r.Reconcile)
}

func (r *ServicesRelay) event(s projectrepo.ServicesSnapshot) projectservices.Event {
	return projectservices.Event{
		ProjectID:       s.ProjectID,
		EnabledServices: s.Services,
		Version:         s.Version,
		OccurredAt:      r.now(),
	}
}

// runRelayLoop calls relay every relayEvery and reconcile every reconcileEvery
// until ctx is cancelled. Failures are logged under name and retried on the
// next tick. A nil logger uses slog.Default().
func runRelayLoop(ctx context.Context, relayEvery, reconcileEvery time.Duration, logger *slog.Logger, name string, relay, reconcile func(context.Context) error) {
	if logger == nil {
		logger = slog.Default()
	}
	relayTick := time.NewTicker(relayEvery)
	defer relayTick.Stop()
	reconcileTick := time.NewTicker(reconcileEvery)
	defer reconcileTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-relayTick.C:
			if err := relay(ctx); err != nil && ctx.Err() == nil {
				logger.Error(name+" relay failed", "error", err)
			}
		case <-reconcileTick.C:
			if err := reconcile(ctx); err != nil && ctx.Err() == nil {
				logger.Error(name+" reconcile failed", "error", err)
			}
		}
	}
}
