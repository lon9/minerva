package projectrepo_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestEnvironmentRepository_CreateListByProjectDelete(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)

	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	created, err := environments.Create(ctx, proj.ID, "production", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}
	if created.ID == "" || created.ProjectID != proj.ID || created.Name != "production" {
		t.Fatalf("created = %+v, want project_id=%s name=production", created, proj.ID)
	}

	got, err := environments.ListByProject(ctx, proj.ID, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], created) {
		t.Fatalf("list = %+v, want [%+v]", got, created)
	}

	if err := environments.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	got, err = environments.ListByProject(ctx, proj.ID, "")
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("list after delete = %+v, want empty", got)
	}
}

func TestEnvironmentRepository_CreateRejectsDuplicateNameWithinProject(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)

	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := environments.Create(ctx, proj.ID, "production", nil); err != nil {
		t.Fatalf("create environment: %v", err)
	}

	_, err = environments.Create(ctx, proj.ID, "production", nil)
	if !errors.Is(err, projectrepo.ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken for a duplicate environment name within the same project", err)
	}
}

func TestEnvironmentRepository_Get(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)

	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	created, err := environments.Create(ctx, proj.ID, "production", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}

	got, err := environments.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !reflect.DeepEqual(got, created) {
		t.Fatalf("got = %+v, want %+v", got, created)
	}
}

func TestEnvironmentRepository_GetReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	environments := projectrepo.NewEnvironmentRepository(pool)

	_, err := environments.Get(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestEnvironmentRepository_DeleteReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	environments := projectrepo.NewEnvironmentRepository(pool)

	err := environments.Delete(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestEnvironmentRepository_DeletingProjectCascadesToEnvironments(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)

	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := environments.Create(ctx, proj.ID, "production", nil); err != nil {
		t.Fatalf("create environment: %v", err)
	}

	if err := projects.Delete(ctx, proj.ID); err != nil {
		t.Fatalf("delete project: %v", err)
	}

	got, err := environments.ListByProject(ctx, proj.ID, "")
	if err != nil {
		t.Fatalf("list after project delete: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("environments survived project deletion: %+v", got)
	}
}

func TestEnvironmentRepository_ReturnsTheProjectsClusterID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)

	proj, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if proj.ClusterID == "" {
		t.Fatal("project has no cluster_id")
	}
	created, err := environments.Create(ctx, proj.ID, "production", nil)
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}

	got, err := environments.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	listed, err := environments.ListByProject(ctx, proj.ID, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if created.ClusterID != proj.ClusterID || got.ClusterID != proj.ClusterID || len(listed) != 1 || listed[0].ClusterID != proj.ClusterID {
		t.Fatalf("cluster ids: created=%q get=%q list=%+v, want %q", created.ClusterID, got.ClusterID, listed, proj.ClusterID)
	}
}

func TestEnvironmentRepository_ListByProjectFiltersByName(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	environments := projectrepo.NewEnvironmentRepository(pool)
	proj, _ := projects.Create(ctx, "my-app", "user-1", "org-1")
	_, _ = environments.Create(ctx, proj.ID, "production", nil)
	staging, _ := environments.Create(ctx, proj.ID, "staging", nil)

	// Act
	got, err := environments.ListByProject(ctx, proj.ID, "staging")

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], staging) {
		t.Fatalf("list = %+v, want [%+v]", got, staging)
	}
}
