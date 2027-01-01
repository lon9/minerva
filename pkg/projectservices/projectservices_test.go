package projectservices_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
	"github.com/lon9/minerva/pkg/projectservices"
)

const testWait = 5 * time.Second

func newBus(t *testing.T) *eventbus.Bus {
	t.Helper()
	bus, err := eventbus.Connect(natstest.NewServer(t), eventbus.WithRetryDelay(20*time.Millisecond))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(bus.Close)
	if err := bus.EnsureStream(context.Background(), projectservices.StreamSpec()); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	return bus
}

func TestSubject_PutsTheProjectIDInTheLastToken(t *testing.T) {
	if got := projectservices.Subject("proj-1"); got != "paas.project.services.proj-1" {
		t.Fatalf("Subject = %q", got)
	}
}

func TestPublishThenSubscribe_RoundTripsTheEvent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus := newBus(t)
	got := make(chan projectservices.Event, 4)
	stop, err := projectservices.Subscribe(ctx, bus, "round-trip", func(_ context.Context, ev projectservices.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()
	want := projectservices.Event{
		ProjectID:       "proj-1",
		EnabledServices: []string{"config", "storage"},
		Version:         3,
		OccurredAt:      time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC),
	}

	// Act
	if err := projectservices.Publish(ctx, bus, want); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != want.ProjectID || !reflect.DeepEqual(ev.EnabledServices, want.EnabledServices) || ev.Version != want.Version || !ev.OccurredAt.Equal(want.OccurredAt) {
			t.Fatalf("got %+v, want %+v", ev, want)
		}
	case <-time.After(testWait):
		t.Fatal("timed out waiting for the event")
	}
}

func TestPublishThenSubscribe_AnEmptySetMeansEveryServiceWasDisabled(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus := newBus(t)
	got := make(chan projectservices.Event, 1)
	stop, err := projectservices.Subscribe(ctx, bus, "empty-set", func(_ context.Context, ev projectservices.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()

	// Act
	if err := projectservices.Publish(ctx, bus, projectservices.Event{ProjectID: "proj-1", Version: 2, OccurredAt: time.Now()}); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if len(ev.EnabledServices) != 0 || ev.Version != 2 {
			t.Fatalf("got %+v, want an empty set at version 2", ev)
		}
	case <-time.After(testWait):
		t.Fatal("timed out waiting for the event")
	}
}

func TestStream_KeepsOnlyTheLatestEventPerProjectSoANewSubscriberSeesTheCurrentSet(t *testing.T) {
	// Arrange: two changes before anyone subscribes.
	ctx := context.Background()
	bus := newBus(t)
	for _, ev := range []projectservices.Event{
		{ProjectID: "proj-1", EnabledServices: []string{"storage"}, Version: 1, OccurredAt: time.Now()},
		{ProjectID: "proj-1", EnabledServices: []string{"config", "storage"}, Version: 2, OccurredAt: time.Now()},
	} {
		if err := projectservices.Publish(ctx, bus, ev); err != nil {
			t.Fatalf("Publish v%d: %v", ev.Version, err)
		}
	}
	got := make(chan projectservices.Event, 4)

	// Act
	stop, err := projectservices.Subscribe(ctx, bus, "late", func(_ context.Context, ev projectservices.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()

	// Assert: replay is a snapshot, not a history.
	select {
	case ev := <-got:
		if ev.Version != 2 {
			t.Fatalf("first replayed event = %+v, want version 2", ev)
		}
	case <-time.After(testWait):
		t.Fatal("timed out waiting for the replay")
	}
	select {
	case ev := <-got:
		t.Fatalf("unexpected second replayed event %+v: the stream must hold one message per project", ev)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestPublish_RequiresAProjectID(t *testing.T) {
	// Arrange
	bus := newBus(t)

	// Act
	err := projectservices.Publish(context.Background(), bus, projectservices.Event{Version: 1})

	// Assert
	if err == nil {
		t.Fatal("Publish succeeded without a project id")
	}
}
