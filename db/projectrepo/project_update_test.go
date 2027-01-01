package projectrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
)

func TestProjectRepository_UpdateNameRenamesAndKeepsImmutableFields(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Act
	updated, err := projects.UpdateName(ctx, created.ID, "renamed", created.Name)

	// Assert
	if err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if updated.Name != "renamed" {
		t.Fatalf("name = %q, want renamed", updated.Name)
	}
	if updated.ID != created.ID || updated.OrganizationID != created.OrganizationID || updated.ClusterID != created.ClusterID || updated.CreatedBy != created.CreatedBy {
		t.Fatalf("immutable fields changed: got %+v, created %+v", updated, created)
	}
	if updated.StateVersion != created.StateVersion {
		t.Fatalf("state_version = %d, want %d (a rename is not a lifecycle transition)", updated.StateVersion, created.StateVersion)
	}
	if !updated.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("updated_at = %v, want after %v", updated.UpdatedAt, created.UpdatedAt)
	}
	got, _ := projects.Get(ctx, created.ID)
	if got.Name != "renamed" {
		t.Fatalf("persisted name = %q, want renamed", got.Name)
	}
}

func TestProjectRepository_UpdateNameReportsNotFoundForUnknownProject(t *testing.T) {
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))

	_, err := projects.UpdateName(context.Background(), "00000000-0000-0000-0000-0000000000aa", "renamed", "old")

	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestProjectRepository_UpdateNameRefusesNonActiveProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err := projects.RequestDeletion(ctx, created.ID, time.Now()); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}

	// Act
	_, err := projects.UpdateName(ctx, created.ID, "renamed", created.Name)

	// Assert
	if !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Fatalf("err = %v, want ErrInvalidState", err)
	}
	got, _ := projects.Get(ctx, created.ID)
	if got.Name != "my-app" {
		t.Fatalf("name = %q, want it unchanged (my-app)", got.Name)
	}
}

// The name the caller's etag was checked against is part of the write, so a
// rename in between is not overwritten.
func TestProjectRepository_UpdateNameRefusesAChangedName(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	created, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := projects.UpdateName(ctx, created.ID, "first", created.Name); err != nil {
		t.Fatalf("first UpdateName: %v", err)
	}

	// Act
	_, err = projects.UpdateName(ctx, created.ID, "second", created.Name)

	// Assert
	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("UpdateName = %v, want etag.ErrMismatch", err)
	}
}
