package main

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
	"github.com/lon9/minerva/pkg/projectservices"
	"github.com/lon9/minerva/pkg/projectstate"
)

func TestConnectEventPublishers_AreOffWhenNoNATSURLIsConfigured(t *testing.T) {
	publishers, closeBus, err := connectEventPublishers(context.Background(), config{})

	if err != nil {
		t.Fatalf("connectEventPublishers: %v", err)
	}
	defer closeBus()
	if publishers.State != nil || publishers.Services != nil {
		t.Fatal("publishers are non-nil without PROJECT_ADMIN_NATS_URL; the event bus must be opt-in")
	}
}

func TestConnectEventPublishers_EnsuresTheStreamsAndPublishesStateEvents(t *testing.T) {
	// Arrange
	ctx := context.Background()
	url := natstest.NewServer(t)
	publishers, closeBus, err := connectEventPublishers(ctx, config{NATSURL: url, NATSReplicas: 1})
	if err != nil {
		t.Fatalf("connectEventPublishers: %v", err)
	}
	defer closeBus()

	// A consumer on a separate connection.
	consumerBus, err := eventbus.Connect(url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer consumerBus.Close()
	got := make(chan projectstate.Event, 1)
	stop, err := projectstate.Subscribe(ctx, consumerBus, "verify", func(_ context.Context, ev projectstate.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe (the stream must already exist): %v", err)
	}
	defer stop()

	// Act
	want := projectstate.Event{ProjectID: "proj-1", State: projectstate.Deleting, Version: 2, OccurredAt: time.Now()}
	if err := publishers.State.PublishState(ctx, want); err != nil {
		t.Fatalf("PublishState: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != "proj-1" || ev.State != projectstate.Deleting || ev.Version != 2 {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
	}
}

func TestConnectEventPublishers_EnsuresTheServicesStreamAndPublishesServicesEvents(t *testing.T) {
	// Arrange (ADR-0100)
	ctx := context.Background()
	url := natstest.NewServer(t)
	publishers, closeBus, err := connectEventPublishers(ctx, config{NATSURL: url, NATSReplicas: 1})
	if err != nil {
		t.Fatalf("connectEventPublishers: %v", err)
	}
	defer closeBus()

	consumerBus, err := eventbus.Connect(url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer consumerBus.Close()
	got := make(chan projectservices.Event, 1)
	stop, err := projectservices.Subscribe(ctx, consumerBus, "verify", func(_ context.Context, ev projectservices.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe (the stream must already exist): %v", err)
	}
	defer stop()

	// Act
	want := projectservices.Event{ProjectID: "proj-1", EnabledServices: []string{"storage"}, Version: 4, OccurredAt: time.Now()}
	if err := publishers.Services.PublishServices(ctx, want); err != nil {
		t.Fatalf("PublishServices: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != "proj-1" || len(ev.EnabledServices) != 1 || ev.EnabledServices[0] != "storage" || ev.Version != 4 {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
	}
}

func TestConnectEventPublishers_FailsForAnUnreachableServer(t *testing.T) {
	_, _, err := connectEventPublishers(context.Background(), config{NATSURL: "nats://127.0.0.1:1", NATSReplicas: 1})

	if err == nil {
		t.Fatal("connectEventPublishers succeeded against a closed port")
	}
}
