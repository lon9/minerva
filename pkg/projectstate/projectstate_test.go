package projectstate_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
	"github.com/lon9/minerva/pkg/projectstate"
)

const testWait = 5 * time.Second

func newBus(t *testing.T) *eventbus.Bus {
	t.Helper()
	bus, err := eventbus.Connect(natstest.NewServer(t), eventbus.WithRetryDelay(20*time.Millisecond))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(bus.Close)
	if err := bus.EnsureStream(context.Background(), projectstate.StreamSpec()); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	return bus
}

func TestSubject_PutsTheProjectIDInTheLastToken(t *testing.T) {
	if got := projectstate.Subject("proj-1"); got != "paas.project.state.proj-1" {
		t.Fatalf("Subject = %q", got)
	}
}

func TestPublishThenSubscribe_RoundTripsTheEvent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	bus := newBus(t)
	got := make(chan projectstate.Event, 4)
	stop, err := projectstate.Subscribe(ctx, bus, "round-trip", func(_ context.Context, ev projectstate.Event) error {
		got <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer stop()
	want := projectstate.Event{
		ProjectID:  "proj-1",
		State:      projectstate.DeleteRequested,
		Version:    3,
		OccurredAt: time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC),
	}

	// Act
	if err := projectstate.Publish(ctx, bus, want); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Assert
	select {
	case ev := <-got:
		if ev.ProjectID != want.ProjectID || ev.State != want.State || ev.Version != want.Version || !ev.OccurredAt.Equal(want.OccurredAt) {
			t.Fatalf("got %+v, want %+v", ev, want)
		}
	case <-time.After(testWait):
		t.Fatal("timed out waiting for the event")
	}
}

func TestPublish_RepublishingTheSameVersionIsDeduplicatedByMessageID(t *testing.T) {
	// Arrange: a relay retry publishes (project, version) twice; an attached consumer must see it once.
	ctx := context.Background()
	bus := newBus(t)
	var mu sync.Mutex
	count := 0
	stop, _ := projectstate.Subscribe(ctx, bus, "dedupe", func(context.Context, projectstate.Event) error {
		mu.Lock()
		defer mu.Unlock()
		count++
		return nil
	})
	defer stop()
	ev := projectstate.Event{ProjectID: "proj-1", State: projectstate.Deleting, Version: 4, OccurredAt: time.Now()}

	// Act
	_ = projectstate.Publish(ctx, bus, ev)
	_ = projectstate.Publish(ctx, bus, ev)
	time.Sleep(300 * time.Millisecond)

	// Assert
	mu.Lock()
	defer mu.Unlock()
	if count != 1 {
		t.Fatalf("handler ran %d times, want 1", count)
	}
}

func TestSubscribe_ALateSubscriberReplaysTheLatestStateOfEveryProject(t *testing.T) {
	// Arrange: ADR-0090 Decision 2 - joining late (or after losing messages) converges by replay.
	ctx := context.Background()
	bus := newBus(t)
	for _, ev := range []projectstate.Event{
		{ProjectID: "p1", State: projectstate.DeleteRequested, Version: 1, OccurredAt: time.Now()},
		{ProjectID: "p1", State: projectstate.Active, Version: 2, OccurredAt: time.Now()},
		{ProjectID: "p2", State: projectstate.Deleting, Version: 5, OccurredAt: time.Now()},
	} {
		if err := projectstate.Publish(ctx, bus, ev); err != nil {
			t.Fatalf("Publish: %v", err)
		}
	}

	// Act
	got := make(chan projectstate.Event, 8)
	stop, _ := projectstate.Subscribe(ctx, bus, "late", func(_ context.Context, ev projectstate.Event) error {
		got <- ev
		return nil
	})
	defer stop()

	// Assert
	latest := map[string]projectstate.Event{}
	for i := range 2 {
		select {
		case ev := <-got:
			latest[ev.ProjectID] = ev
		case <-time.After(testWait):
			t.Fatalf("received %d events, want 2", i)
		}
	}
	if latest["p1"].State != projectstate.Active || latest["p1"].Version != 2 || latest["p2"].State != projectstate.Deleting {
		t.Fatalf("replayed %+v", latest)
	}
}

func TestParseState_AcceptsTheFourLifecycleStatesAndRejectsOthers(t *testing.T) {
	for _, s := range []string{"ACTIVE", "DELETE_REQUESTED", "DELETING", "DELETED"} {
		if got, err := projectstate.ParseState(s); err != nil || string(got) != s {
			t.Errorf("ParseState(%q) = %q, %v", s, got, err)
		}
	}
	if _, err := projectstate.ParseState("BOGUS"); err == nil {
		t.Error("ParseState accepted BOGUS")
	}
}

func TestPublish_RejectsAnEventWithAnUnknownStateOrNoProject(t *testing.T) {
	bus := newBus(t)
	ctx := context.Background()

	if err := projectstate.Publish(ctx, bus, projectstate.Event{ProjectID: "p", State: "BOGUS", Version: 1}); err == nil {
		t.Error("Publish accepted an unknown state")
	}
	if err := projectstate.Publish(ctx, bus, projectstate.Event{State: projectstate.Active, Version: 1}); err == nil {
		t.Error("Publish accepted an empty project id")
	}
}
