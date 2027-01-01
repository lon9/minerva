package projectrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestProjectRepository_EveryStateTransitionBumpsStateVersion(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, _ := projects.Create(ctx, "app", "u", "org-1")
	version := func() int64 { p, _ := projects.Get(ctx, created.ID); return p.StateVersion }

	// Act / Assert
	if got := version(); got != 0 {
		t.Fatalf("new project state_version = %d, want 0", got)
	}
	_ = projects.RequestDeletion(ctx, created.ID, time.Now())
	if got := version(); got != 1 {
		t.Fatalf("after RequestDeletion = %d, want 1", got)
	}
	_ = projects.RequestDeletion(ctx, created.ID, time.Now()) // idempotent retry: no change
	if got := version(); got != 1 {
		t.Fatalf("after an idempotent RequestDeletion = %d, want 1 (no transition happened)", got)
	}
	_ = projects.Undelete(ctx, created.ID)
	if got := version(); got != 2 {
		t.Fatalf("after Undelete = %d, want 2", got)
	}
	_ = projects.RequestDeletion(ctx, created.ID, time.Now())
	_ = projects.MarkDeleting(ctx, created.ID)
	_ = projects.MarkDeleted(ctx, created.ID)
	if got := version(); got != 5 {
		t.Fatalf("after DELETE_REQUESTED, DELETING, DELETED = %d, want 5", got)
	}
}

func TestProjectRepository_ListUnpublishedReturnsProjectsWhoseLatestStateWasNotPublished(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	untouched, _ := projects.Create(ctx, "untouched", "u", "org-1")
	changed, _ := projects.Create(ctx, "changed", "u", "org-1")
	_ = projects.RequestDeletion(ctx, changed.ID, time.Now())

	// Act
	got, err := projects.ListUnpublished(ctx, 100)

	// Assert
	if err != nil {
		t.Fatalf("ListUnpublished: %v", err)
	}
	if len(got) != 1 || got[0].ID != changed.ID || got[0].StateVersion != 1 {
		t.Fatalf("ListUnpublished = %+v, want only %s at version 1 (never-changed %s has nothing to publish)", got, changed.ID, untouched.ID)
	}
}

func TestProjectRepository_MarkPublishedRemovesItFromTheListOnlyIfTheVersionStillMatches(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	p, _ := projects.Create(ctx, "app", "u", "org-1")
	_ = projects.RequestDeletion(ctx, p.ID, time.Now()) // version 1

	// Act: publish version 1, but the state advances to version 2 meanwhile.
	_ = projects.Undelete(ctx, p.ID)
	if err := projects.MarkPublished(ctx, p.ID, 1); err != nil {
		t.Fatalf("MarkPublished: %v", err)
	}

	// Assert: version 2 is still unpublished.
	got, _ := projects.ListUnpublished(ctx, 100)
	if len(got) != 1 || got[0].StateVersion != 2 {
		t.Fatalf("after publishing v1 while at v2: %+v, want the project still listed at version 2", got)
	}
	if err := projects.MarkPublished(ctx, p.ID, 2); err != nil {
		t.Fatalf("MarkPublished(2): %v", err)
	}
	if got, _ := projects.ListUnpublished(ctx, 100); len(got) != 0 {
		t.Fatalf("after publishing v2: %+v, want none", got)
	}
}

func TestProjectRepository_MarkPublishedNeverMovesBackwards(t *testing.T) {
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	p, _ := projects.Create(ctx, "app", "u", "org-1")
	_ = projects.RequestDeletion(ctx, p.ID, time.Now())
	_ = projects.Undelete(ctx, p.ID) // version 2
	_ = projects.MarkPublished(ctx, p.ID, 2)

	_ = projects.MarkPublished(ctx, p.ID, 1) // a late, stale acknowledgement

	if got, _ := projects.ListUnpublished(ctx, 100); len(got) != 0 {
		t.Fatalf("a stale MarkPublished(1) re-queued the project: %+v", got)
	}
}

func TestProjectRepository_ListStateChangedReturnsEveryProjectThatEverLeftTheInitialState(t *testing.T) {
	// Arrange: the periodic reconciliation republishes exactly these (ADR-0090
	// Decision 3). A Project whose state returned to ACTIVE is included: if the
	// ACTIVE message is lost, IAM would otherwise keep treating it as suspended.
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	_, _ = projects.Create(ctx, "never-changed", "u", "org-1")
	requested, _ := projects.Create(ctx, "requested", "u", "org-1")
	deleting, _ := projects.Create(ctx, "deleting", "u", "org-1")
	_ = projects.RequestDeletion(ctx, requested.ID, time.Now())
	_ = projects.RequestDeletion(ctx, deleting.ID, time.Now())
	_ = projects.MarkDeleting(ctx, deleting.ID)
	restored, _ := projects.Create(ctx, "restored", "u", "org-1")
	_ = projects.RequestDeletion(ctx, restored.ID, time.Now())
	if err := projects.Undelete(ctx, restored.ID); err != nil {
		t.Fatalf("Undelete: %v", err)
	}

	// Act
	got, err := projects.ListStateChanged(ctx)

	// Assert
	if err != nil {
		t.Fatalf("ListStateChanged: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ListStateChanged = %+v, want the requested, deleting and restored projects", got)
	}
}
