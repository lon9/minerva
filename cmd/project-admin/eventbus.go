package main

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/projectservices"
	"github.com/lon9/minerva/pkg/projectstate"
	"github.com/lon9/minerva/services/project"
)

// eventPublishers are Project Service's event-bus publishers. Both are nil
// when the event bus is off.
type eventPublishers struct {
	// State publishes Project lifecycle state (ADR-0090).
	State project.StatePublisher
	// Services publishes each Project's enabled services (ADR-0100).
	Services project.ServicesPublisher
}

// connectEventPublishers connects Project Service to NATS JetStream and
// ensures the PROJECT_STATE (ADR-0090) and PROJECT_SERVICES (ADR-0100) streams
// exist. With no NATSURL it returns nil publishers and a no-op close, so a
// deployment without the event bus runs unchanged (same opt-in shape as audit
// and notifications).
func connectEventPublishers(ctx context.Context, cfg config) (eventPublishers, func(), error) {
	if cfg.NATSURL == "" {
		return eventPublishers{}, func() {}, nil
	}
	bus, err := eventbus.Connect(cfg.NATSURL, eventbus.WithReplicas(cfg.NATSReplicas))
	if err != nil {
		return eventPublishers{}, nil, fmt.Errorf("project-admin: connect event bus: %w", err)
	}
	for _, spec := range []eventbus.StreamSpec{projectstate.StreamSpec(), projectservices.StreamSpec()} {
		if err := bus.EnsureStream(ctx, spec); err != nil {
			bus.Close()
			return eventPublishers{}, nil, fmt.Errorf("project-admin: %w", err)
		}
	}
	return eventPublishers{
		State: project.StatePublisherFunc(func(ctx context.Context, ev projectstate.Event) error {
			return projectstate.Publish(ctx, bus, ev)
		}),
		Services: project.ServicesPublisherFunc(func(ctx context.Context, ev projectservices.Event) error {
			return projectservices.Publish(ctx, bus, ev)
		}),
	}, bus.Close, nil
}
