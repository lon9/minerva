package projectrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestProjectRepository_NewProjectIsActiveWithNoDeleteRequestedAt(t *testing.T) {
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))

	created, err := projects.Create(ctx, "my-app", "user-1", "org-1")

	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.State != projectrepo.StateActive || created.DeleteRequestedAt != nil {
		t.Fatalf("state = %q, delete_requested_at = %v; want ACTIVE, nil", created.State, created.DeleteRequestedAt)
	}
}

func TestProjectRepository_RequestDeletionThenUndeleteRoundTrips(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	requestedAt := time.Now().UTC().Truncate(time.Microsecond)

	// Act
	if err := projects.RequestDeletion(ctx, created.ID, requestedAt); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	requested, _ := projects.Get(ctx, created.ID)
	if err := projects.Undelete(ctx, created.ID); err != nil {
		t.Fatalf("Undelete: %v", err)
	}
	restored, _ := projects.Get(ctx, created.ID)

	// Assert
	if requested.State != projectrepo.StateDeleteRequested || requested.DeleteRequestedAt == nil || !requested.DeleteRequestedAt.Equal(requestedAt) {
		t.Fatalf("after RequestDeletion: state=%q at=%v, want DELETE_REQUESTED at %v", requested.State, requested.DeleteRequestedAt, requestedAt)
	}
	if restored.State != projectrepo.StateActive || restored.DeleteRequestedAt != nil {
		t.Fatalf("after Undelete: state=%q at=%v, want ACTIVE, nil", restored.State, restored.DeleteRequestedAt)
	}
}

func TestProjectRepository_RequestDeletionIsIdempotentAndKeepsTheOriginalTimestamp(t *testing.T) {
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	first := time.Now().UTC().Truncate(time.Microsecond)
	_ = projects.RequestDeletion(ctx, created.ID, first)

	err := projects.RequestDeletion(ctx, created.ID, first.Add(time.Hour))

	got, _ := projects.Get(ctx, created.ID)
	if err != nil || !got.DeleteRequestedAt.Equal(first) {
		t.Fatalf("err=%v at=%v, want nil and the first timestamp %v (the grace period must not be extended by a retry)", err, got.DeleteRequestedAt, first)
	}
}

func TestProjectRepository_UndeleteRejectsAnActiveProject(t *testing.T) {
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, _ := projects.Create(ctx, "my-app", "user-1", "org-1")

	err := projects.Undelete(ctx, created.ID)

	if !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("Undelete on ACTIVE = %v, want ErrInvalidState", err)
	}
}

func TestProjectRepository_StateTransitionsReturnErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	const missing = "11111111-1111-1111-1111-111111111111"

	for name, err := range map[string]error{
		"RequestDeletion": projects.RequestDeletion(ctx, missing, time.Now()),
		"Undelete":        projects.Undelete(ctx, missing),
		"MarkDeleting":    projects.MarkDeleting(ctx, missing),
		"MarkDeleted":     projects.MarkDeleted(ctx, missing),
	} {
		if !errors.Is(err, projectrepo.ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", name, err)
		}
	}
}

func TestProjectRepository_DeletingCannotBeUndeletedAndDeletedFollowsDeleting(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	_ = projects.RequestDeletion(ctx, created.ID, time.Now())

	// Act / Assert
	if err := projects.MarkDeleted(ctx, created.ID); !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("MarkDeleted from DELETE_REQUESTED = %v, want ErrInvalidState", err)
	}
	if err := projects.MarkDeleting(ctx, created.ID); err != nil {
		t.Fatalf("MarkDeleting: %v", err)
	}
	if err := projects.Undelete(ctx, created.ID); !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("Undelete from DELETING = %v, want ErrInvalidState (restoration is impossible once DELETING)", err)
	}
	if err := projects.RequestDeletion(ctx, created.ID, time.Now()); !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("RequestDeletion from DELETING = %v, want ErrInvalidState", err)
	}
	if err := projects.MarkDeleted(ctx, created.ID); err != nil {
		t.Fatalf("MarkDeleted: %v", err)
	}
	got, _ := projects.Get(ctx, created.ID)
	if got.State != projectrepo.StateDeleted {
		t.Fatalf("state = %q, want DELETED (tombstone row kept)", got.State)
	}
}

func TestProjectRepository_ListDeletionExpiredReturnsOnlyRequestsOlderThanTheCutoff(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	now := time.Now().UTC()
	old, _ := projects.Create(ctx, "old", "u", "org-1")
	recent, _ := projects.Create(ctx, "recent", "u", "org-1")
	_, _ = projects.Create(ctx, "active", "u", "org-1")
	_ = projects.RequestDeletion(ctx, old.ID, now.Add(-31*24*time.Hour))
	_ = projects.RequestDeletion(ctx, recent.ID, now.Add(-1*24*time.Hour))

	// Act
	got, err := projects.ListDeletionExpired(ctx, now.Add(-30*24*time.Hour))

	// Assert
	if err != nil {
		t.Fatalf("ListDeletionExpired: %v", err)
	}
	if len(got) != 1 || got[0].ID != old.ID {
		t.Fatalf("expired = %+v, want only %s", got, old.ID)
	}
}

func TestProjectRepository_ListDeletingReturnsOnlyProjectsInTheDeletingState(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	deleting, _ := projects.Create(ctx, "deleting", "u", "org-1")
	requested, _ := projects.Create(ctx, "requested", "u", "org-1")
	_, _ = projects.Create(ctx, "active", "u", "org-1")
	_ = projects.RequestDeletion(ctx, deleting.ID, time.Now())
	_ = projects.MarkDeleting(ctx, deleting.ID)
	_ = projects.RequestDeletion(ctx, requested.ID, time.Now())

	// Act
	got, err := projects.ListDeleting(ctx)

	// Assert
	if err != nil {
		t.Fatalf("ListDeleting: %v", err)
	}
	if len(got) != 1 || got[0].ID != deleting.ID {
		t.Fatalf("ListDeleting = %+v, want only %s", got, deleting.ID)
	}
}
