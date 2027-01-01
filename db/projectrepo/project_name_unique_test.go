package projectrepo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestProjectRepository_Create_rejectsDuplicateNameWithinOrganization(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	if _, err := projects.Create(ctx, "shop", "user-1", "org-1"); err != nil {
		t.Fatalf("first create: %v", err)
	}

	// Act
	_, err := projects.Create(ctx, "shop", "user-2", "org-1")

	// Assert
	if !errors.Is(err, projectrepo.ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
}

func TestProjectRepository_Create_allowsSameNameInAnotherOrganization(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	if _, err := projects.Create(ctx, "shop", "user-1", "org-1"); err != nil {
		t.Fatalf("first create: %v", err)
	}

	// Act
	_, err := projects.Create(ctx, "shop", "user-1", "org-2")

	// Assert
	if err != nil {
		t.Fatalf("create in another organization: %v", err)
	}
}

func TestProjectRepository_UpdateName_rejectsNameTakenWithinOrganization(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	if _, err := projects.Create(ctx, "shop", "user-1", "org-1"); err != nil {
		t.Fatalf("create shop: %v", err)
	}
	other, err := projects.Create(ctx, "blog", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create blog: %v", err)
	}

	// Act
	_, err = projects.UpdateName(ctx, other.ID, "shop", other.Name)

	// Assert
	if !errors.Is(err, projectrepo.ErrNameTaken) {
		t.Fatalf("err = %v, want ErrNameTaken", err)
	}
}

func TestProjectRepository_Create_reusesNameOfDeletedProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	old, err := projects.Create(ctx, "shop", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := projects.RequestDeletion(ctx, old.ID, time.Now()); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	if err := projects.MarkDeleting(ctx, old.ID); err != nil {
		t.Fatalf("mark deleting: %v", err)
	}

	// Act & Assert: the name is held until the Project is DELETED.
	if _, err := projects.Create(ctx, "shop", "user-1", "org-1"); !errors.Is(err, projectrepo.ErrNameTaken) {
		t.Fatalf("create while DELETING: err = %v, want ErrNameTaken", err)
	}
	if err := projects.MarkDeleted(ctx, old.ID); err != nil {
		t.Fatalf("mark deleted: %v", err)
	}
	if _, err := projects.Create(ctx, "shop", "user-1", "org-1"); err != nil {
		t.Fatalf("create after DELETED: %v", err)
	}
}
