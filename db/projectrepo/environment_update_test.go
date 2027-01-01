package projectrepo_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestEnvironmentRepository_UpdateNameRenamesAndKeepsIdentity(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	proj, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	created, err := environments.Create(ctx, proj.ID, "staging", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}

	// Act
	updated, err := environments.Update(ctx, created.ID, "qa", nil, created.UpdatedAt)

	// Assert
	if err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if !updated.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("updated_at = %v, want it advanced past %v", updated.UpdatedAt, created.UpdatedAt)
	}
	want := created
	want.Name = "qa"
	want.UpdatedAt = updated.UpdatedAt
	if !reflect.DeepEqual(updated, want) {
		t.Fatalf("updated = %+v, want %+v", updated, want)
	}
	got, _ := environments.Get(ctx, created.ID)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("persisted = %+v, want %+v", got, want)
	}
}

func TestEnvironmentRepository_UpdateNameReportsNotFoundForUnknownEnvironment(t *testing.T) {
	environments := projectrepo.NewEnvironmentRepository(dbtest.NewPostgres(t))

	_, err := environments.Update(context.Background(), "00000000-0000-0000-0000-0000000000aa", "qa", nil, time.Now())

	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestEnvironmentRepository_UpdateNameReportsNameTakenWithinProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	proj, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	_, _ = environments.Create(ctx, proj.ID, "production", nil)
	staging, _ := environments.Create(ctx, proj.ID, "staging", nil)

	// Act
	_, err := environments.Update(ctx, staging.ID, "production", nil, staging.UpdatedAt)

	// Assert
	if !errors.Is(err, projectrepo.ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
	got, _ := environments.Get(ctx, staging.ID)
	if got.Name != "staging" {
		t.Fatalf("name = %q, want it unchanged (staging)", got.Name)
	}
}

func TestEnvironmentRepository_UpdateNameAllowsSameNameInAnotherProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	projA, _ := projects.Create(ctx, "a", "user-1", "org-1")
	projB, _ := projects.Create(ctx, "b", "user-1", "org-1")
	_, _ = environments.Create(ctx, projA.ID, "production", nil)
	envB, _ := environments.Create(ctx, projB.ID, "staging", nil)

	// Act
	updated, err := environments.Update(ctx, envB.ID, "production", nil, envB.UpdatedAt)

	// Assert
	if err != nil || updated.Name != "production" {
		t.Fatalf("UpdateName = %+v, %v; want renamed without error", updated, err)
	}
}

func TestEnvironmentRepository_UpdateNameReportsStaleWhenChangedSinceRead(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	proj, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	created, _ := environments.Create(ctx, proj.ID, "staging", nil)
	if _, err := environments.Update(ctx, created.ID, "qa", nil, created.UpdatedAt); err != nil {
		t.Fatalf("first update: %v", err)
	}

	// Act: a second writer still holds the updated_at it read before the first update.
	_, err := environments.Update(ctx, created.ID, "prod", nil, created.UpdatedAt)

	// Assert
	if !errors.Is(err, projectrepo.ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
	got, _ := environments.Get(ctx, created.ID)
	if got.Name != "qa" {
		t.Fatalf("name = %q, want it unchanged by the stale update (qa)", got.Name)
	}
}
