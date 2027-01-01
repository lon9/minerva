package projectrepo_test

import (
	"context"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestProjectRepository_FindMissingProjectIDs_ReturnsUnknownAndDeletedProjects(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	active := mustCreateProject(t, projects, "active")
	deleteRequested := mustCreateProject(t, projects, "delete-requested")
	deleted := mustCreateProject(t, projects, "deleted")
	if err := projects.RequestDeletion(ctx, deleteRequested.ID, time.Now()); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	if err := projects.RequestDeletion(ctx, deleted.ID, time.Now()); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	if err := projects.MarkDeleting(ctx, deleted.ID); err != nil {
		t.Fatalf("mark deleting: %v", err)
	}
	if err := projects.MarkDeleted(ctx, deleted.ID); err != nil {
		t.Fatalf("mark deleted: %v", err)
	}
	unknown := uuid.New().String()

	// Act
	got, err := projects.FindMissingProjectIDs(ctx, []string{unknown, active.ID, deleted.ID, deleteRequested.ID})

	// Assert
	if err != nil {
		t.Fatalf("FindMissingProjectIDs: %v", err)
	}
	if want := []string{unknown, deleted.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing = %v, want %v (unknown and DELETED only, input order)", got, want)
	}
}

func TestProjectRepository_FindMissingProjectIDs_ReturnsNothingWhenAllExist(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	p := mustCreateProject(t, projects, "only")

	// Act
	got, err := projects.FindMissingProjectIDs(ctx, []string{p.ID})

	// Assert
	if err != nil {
		t.Fatalf("FindMissingProjectIDs: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("missing = %v, want none", got)
	}
}

func TestEnvironmentRepository_FindMissingEnvironmentIDs_ReturnsOnlyAbsentEnvironments(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	p := mustCreateProject(t, projects, "app")
	present, err := environments.Create(ctx, p.ID, "production", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}
	removed, err := environments.Create(ctx, p.ID, "staging", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}
	if err := environments.Delete(ctx, removed.ID); err != nil {
		t.Fatalf("delete environment: %v", err)
	}
	unknown := uuid.New().String()

	// Act
	got, err := environments.FindMissingEnvironmentIDs(ctx, []string{removed.ID, present.ID, unknown})

	// Assert
	if err != nil {
		t.Fatalf("FindMissingEnvironmentIDs: %v", err)
	}
	if want := []string{removed.ID, unknown}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}

func mustCreateProject(t *testing.T, projects *projectrepo.ProjectRepository, name string) projectrepo.Project {
	t.Helper()
	p, err := projects.Create(context.Background(), name, "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project %s: %v", name, err)
	}
	return p
}
