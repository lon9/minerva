package main

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/projectservices"
)

// projectServicesConsumer is IAM Admin's durable consumer name on the
// PROJECT_SERVICES stream. It is stable across restarts so unacknowledged
// events are redelivered, and shared by every IAM Admin replica so each event
// is applied once.
const projectServicesConsumer = "iam-admin-project-services"

// startProjectServicesSubscriber connects to NATS JetStream, ensures the
// PROJECT_SERVICES stream exists, and delivers each Project enabled-services
// event to handle (ADR-0100). With no NATSURL it returns a no-op stop, so a
// deployment without the event bus runs unchanged (same opt-in shape as
// startProjectStateSubscriber). The returned stop drains in-flight events and
// disconnects.
func startProjectServicesSubscriber(ctx context.Context, cfg config, handle projectservices.Handler) (stop func(), err error) {
	if cfg.NATSURL == "" {
		return func() {}, nil
	}
	bus, err := eventbus.Connect(cfg.NATSURL,
		eventbus.WithReplicas(cfg.NATSReplicas),
		eventbus.WithMeter(otel.Meter(eventbus.OTelMeterName)))
	if err != nil {
		return nil, fmt.Errorf("iam-admin: connect event bus: %w", err)
	}
	if err := bus.EnsureStream(ctx, projectservices.StreamSpec()); err != nil {
		bus.Close()
		return nil, fmt.Errorf("iam-admin: %w", err)
	}
	stopSubscription, err := projectservices.Subscribe(ctx, bus, projectServicesConsumer, handle)
	if err != nil {
		bus.Close()
		return nil, fmt.Errorf("iam-admin: %w", err)
	}
	return func() {
		stopSubscription()
		bus.Close()
	}, nil
}
