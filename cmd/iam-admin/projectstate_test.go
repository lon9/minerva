package main

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
	"github.com/lon9/minerva/pkg/projectstate"
)

func TestLoadConfig_NATSIsOffByDefaultAndParsesOverrides(t *testing.T) {
	setRequiredEnv(t)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NATSURL != "" || cfg.NATSReplicas != 1 {
		t.Fatalf("defaults = %q/%d, want off and 1 replica", cfg.NATSURL, cfg.NATSReplicas)
	}

	t.Setenv("IAM_ADMIN_NATS_URL", "nats://nats:4222")
	t.Setenv("IAM_ADMIN_NATS_REPLICAS", "3")
	cfg, err = loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NATSURL != "nats://nats:4222" || cfg.NATSReplicas != 3 {
		t.Fatalf("got %q/%d", cfg.NATSURL, cfg.NATSReplicas)
	}
}

func TestStartProjectStateSubscriber_IsOffWhenNoNATSURLIsConfigured(t *testing.T) {
	stop, err := startProjectStateSubscriber(context.Background(), config{}, func(context.Context, projectstate.Event) error { return nil })

	if err != nil {
		t.Fatalf("startProjectStateSubscriber: %v", err)
	}
	stop() // must be safe to call
}

func TestStartProjectStateSubscriber_DeliversPublishedStateEventsToTheHandler(t *testing.T) {
	// Arrange
	ctx := context.Background()
	url := natstest.NewServer(t)
	got := make(chan projectstate.Event, 1)
	stop, err := startProjectStateSubscriber(ctx, config{NATSURL: url, NATSReplicas: 1}, func(_ context.Context, ev projectstate.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("startProjectStateSubscriber: %v", err)
	}
	defer stop()

	publisher, err := eventbus.Connect(url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer publisher.Close()

	// Act
	want := projectstate.Event{ProjectID: "proj-1", State: projectstate.DeleteRequested, Version: 1, OccurredAt: time.Now()}
	if err := projectstate.Publish(ctx, publisher, want); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != "proj-1" || ev.State != projectstate.DeleteRequested || ev.Version != 1 {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event reached the handler")
	}
}

func TestStartProjectStateSubscriber_ReplaysStateThatWasPublishedBeforeItStarted(t *testing.T) {
	// Arrange: the last-value stream lets a late IAM converge (ADR-0090 Decision 2).
	ctx := context.Background()
	url := natstest.NewServer(t)
	publisher, err := eventbus.Connect(url)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer publisher.Close()
	if err := publisher.EnsureStream(ctx, projectstate.StreamSpec()); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	if err := projectstate.Publish(ctx, publisher, projectstate.Event{ProjectID: "old", State: projectstate.Deleting, Version: 2, OccurredAt: time.Now()}); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Act
	got := make(chan projectstate.Event, 1)
	stop, err := startProjectStateSubscriber(ctx, config{NATSURL: url, NATSReplicas: 1}, func(_ context.Context, ev projectstate.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("startProjectStateSubscriber: %v", err)
	}
	defer stop()

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != "old" || ev.State != projectstate.Deleting {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the earlier state was not replayed")
	}
}

func TestStartProjectStateSubscriber_FailsForAnUnreachableServer(t *testing.T) {
	_, err := startProjectStateSubscriber(context.Background(), config{NATSURL: "nats://127.0.0.1:1", NATSReplicas: 1}, nil)

	if err == nil {
		t.Fatal("startProjectStateSubscriber succeeded against a closed port")
	}
}
