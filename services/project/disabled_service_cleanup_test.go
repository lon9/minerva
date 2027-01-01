package project_test

import (
	"context"
	"slices"
	"testing"

	"github.com/lon9/minerva/services/project"
)

// ADR-0076 Decision 5: DisableService keeps what the service stored, so every cleanup still
// reaches a service the Project once enabled.

func disabledAfterUse(t *testing.T, services ...string) *memEnablementRepo {
	t.Helper()
	repo := newMemEnablementRepo(services...)
	for _, s := range services {
		if err := repo.Delete(context.Background(), "p", s); err != nil {
			t.Fatalf("disable %s: %v", s, err)
		}
	}
	return repo
}

func TestDeletionCascade_CleansUpServicesThatWereDisabled(t *testing.T) {
	// Arrange: build was used and then disabled; application was never enabled and is build's
	// dependency, registry too.
	f := newCascadeFixture(t, nil, deletingProject())
	cascade := project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects: f.projects, Tasks: f.tasks, Registry: cascadeRegistry(),
		Enablements: disabledAfterUse(t, "build", "storage"),
		Deleter:     f.deleter, Events: f.events, Locker: noLocker{},
	})

	// Act: one stage per tick.
	var calls []string
	for range 4 {
		if err := cascade.Tick(context.Background()); err != nil {
			t.Fatalf("Tick: %v", err)
		}
		calls = append(calls, f.deleter.takeCalls()...)
	}

	// Assert
	for _, want := range []string{"ep-build", "ep-storage", "ep-iam"} {
		if !slices.Contains(calls, want) {
			t.Errorf("called %v, want %s too", calls, want)
		}
	}
	if slices.Contains(calls, "ep-release") {
		t.Errorf("called %v, want no call to the never-enabled release", calls)
	}
}

func TestEnvironmentDeletionHook_NotifiesServicesThatWereDisabled(t *testing.T) {
	// Arrange
	notifier := &fakeEnvironmentDeletedNotifier{}
	hook := project.NewEnvironmentDeletionHook(disabledAfterUse(t, "database"), namedResolver{}, notifier)

	// Act
	err := hook.OnEnvironmentDeleted(context.Background(), "p", "e", "c")

	// Assert
	want := []string{"database:9000", "application:9000"}
	if err != nil || !slices.Equal(notifier.endpoints, want) {
		t.Fatalf("notified %v, %v; want %v", notifier.endpoints, err, want)
	}
}

type closedTaskNotifier struct{ endpoints []string }

func (n *closedTaskNotifier) NotifyTaskClosed(_ context.Context, endpoint, _, _, _ string) (bool, error) {
	n.endpoints = append(n.endpoints, endpoint)
	return true, nil
}

func TestTaskResourceHook_NotifiesServicesThatWereDisabled(t *testing.T) {
	// Arrange: routing was never enabled.
	notifier := &closedTaskNotifier{}
	hook := project.NewTaskResourceHook([]string{"routing", "pubsub"}, disabledAfterUse(t, "pubsub"), namedResolver{}, notifier)

	// Act
	done, err := hook.OnTaskClosed(context.Background(), "p", "t", "c1")

	// Assert
	want := []string{"pubsub:9000"}
	if err != nil || !done || !slices.Equal(notifier.endpoints, want) {
		t.Fatalf("notified %v, done=%v, %v; want %v", notifier.endpoints, done, err, want)
	}
}
