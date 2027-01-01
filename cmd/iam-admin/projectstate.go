package main

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/projectstate"
)

// projectStateConsumer is IAM Admin's durable consumer name on the
// PROJECT_STATE stream. It is stable across restarts so unacknowledged events
// are redelivered, and shared by every IAM Admin replica so each event is
// applied once.
const projectStateConsumer = "iam-admin-project-state"

// startProjectStateSubscriber connects to NATS JetStream, ensures the
// PROJECT_STATE stream exists, and delivers each Project state event to
// handle (ADR-0090). With no NATSURL it returns a no-op stop, so a deployment
// without the event bus runs unchanged (same opt-in shape as audit and
// notifications). The returned stop drains in-flight events and disconnects.
func startProjectStateSubscriber(ctx context.Context, cfg config, handle projectstate.Handler) (stop func(), err error) {
	if cfg.NATSURL == "" {
		return func() {}, nil
	}
	bus, err := eventbus.Connect(cfg.NATSURL,
		eventbus.WithReplicas(cfg.NATSReplicas),
		eventbus.WithMeter(otel.Meter(eventbus.OTelMeterName)))
	if err != nil {
		return nil, fmt.Errorf("iam-admin: connect event bus: %w", err)
	}
	if err := bus.EnsureStream(ctx, projectstate.StreamSpec()); err != nil {
		bus.Close()
		return nil, fmt.Errorf("iam-admin: %w", err)
	}
	stopSubscription, err := projectstate.Subscribe(ctx, bus, projectStateConsumer, handle)
	if err != nil {
		bus.Close()
		return nil, fmt.Errorf("iam-admin: %w", err)
	}
	return func() {
		stopSubscription()
		bus.Close()
	}, nil
}
