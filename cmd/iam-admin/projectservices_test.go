package main

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
	"github.com/lon9/minerva/pkg/projectservices"
)

func TestStartProjectServicesSubscriber_IsOffWhenNoNATSURLIsConfigured(t *testing.T) {
	stop, err := startProjectServicesSubscriber(context.Background(), config{}, func(context.Context, projectservices.Event) error { return nil })

	if err != nil {
		t.Fatalf("startProjectServicesSubscriber: %v", err)
	}
	stop() // must be safe to call
}

func TestStartProjectServicesSubscriber_DeliversPublishedEventsToTheHandler(t *testing.T) {
	// Arrange
	ctx := context.Background()
	url := natstest.NewServer(t)
	got := make(chan projectservices.Event, 1)
	stop, err := startProjectServicesSubscriber(ctx, config{NATSURL: url, NATSReplicas: 1}, func(_ context.Context, ev projectservices.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("startProjectServicesSubscriber: %v", err)
	}
	defer stop()

	publisher, err := eventbus.Connect(url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer publisher.Close()

	// Act
	want := projectservices.Event{ProjectID: "proj-1", EnabledServices: []string{"storage"}, Version: 1, OccurredAt: time.Now()}
	if err := projectservices.Publish(ctx, publisher, want); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != "proj-1" || len(ev.EnabledServices) != 1 || ev.EnabledServices[0] != "storage" || ev.Version != 1 {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event reached the handler")
	}
}

func TestStartProjectServicesSubscriber_ReplaysTheSetThatWasPublishedBeforeItStarted(t *testing.T) {
	// Arrange: the last-value stream lets a late IAM converge (ADR-0100 Decision 2).
	ctx := context.Background()
	url := natstest.NewServer(t)
	publisher, err := eventbus.Connect(url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer publisher.Close()
	if err := publisher.EnsureStream(ctx, projectservices.StreamSpec()); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	if err := projectservices.Publish(ctx, publisher, projectservices.Event{ProjectID: "old", EnabledServices: []string{"config"}, Version: 2, OccurredAt: time.Now()}); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Act
	got := make(chan projectservices.Event, 1)
	stop, err := startProjectServicesSubscriber(ctx, config{NATSURL: url, NATSReplicas: 1}, func(_ context.Context, ev projectservices.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("startProjectServicesSubscriber: %v", err)
	}
	defer stop()

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != "old" || len(ev.EnabledServices) != 1 || ev.EnabledServices[0] != "config" {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the earlier set was not replayed")
	}
}

func TestStartProjectServicesSubscriber_FailsForAnUnreachableServer(t *testing.T) {
	_, err := startProjectServicesSubscriber(context.Background(), config{NATSURL: "nats://127.0.0.1:1", NATSReplicas: 1}, nil)

	if err == nil {
		t.Fatal("startProjectServicesSubscriber succeeded against a closed port")
	}
}
