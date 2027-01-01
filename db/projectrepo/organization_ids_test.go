package projectrepo_test

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

func TestProjectRepository_OrganizationIDs_ResolvesKnownProjectsIncludingDeletedOnes(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)
	active, err := projects.Create(ctx, "active", "user-1", "org-a")
	if err != nil {
		t.Fatalf("create active: %v", err)
	}
	deleted, err := projects.Create(ctx, "deleted", "user-1", "org-b")
	if err != nil {
		t.Fatalf("create deleted: %v", err)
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

	// Act
	got, err := projects.OrganizationIDs(ctx, []string{active.ID, deleted.ID, uuid.New().String()})

	// Assert
	if err != nil {
		t.Fatalf("OrganizationIDs: %v", err)
	}
	want := map[string]string{active.ID: "org-a", deleted.ID: "org-b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OrganizationIDs = %v, want %v (a deleted project's earlier usage still belongs to its organization; unknown ids are left out)", got, want)
	}
}

func TestProjectRepository_ListProjectIdsByOrganization_PagesThroughOneOrganizationsProjectsOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	projects := projectrepo.NewProjectRepository(dbtest.NewPostgres(t))
	var want []string
	for _, name := range []string{"a", "b", "c"} {
		p, err := projects.Create(ctx, name, "user-1", "org-a")
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		want = append(want, p.ID)
	}
	if _, err := projects.Create(ctx, "other", "user-1", "org-b"); err != nil {
		t.Fatalf("create other: %v", err)
	}
	sort.Strings(want)

	// Act: two pages of 2 and 1
	first, token, err := projects.ListProjectIdsByOrganization(ctx, "org-a", 2, "")
	if err != nil || token == "" {
		t.Fatalf("first page: %v token=%q", err, token)
	}
	second, token2, err := projects.ListProjectIdsByOrganization(ctx, "org-a", 2, token)

	// Assert
	if err != nil || token2 != "" {
		t.Fatalf("second page: %v token=%q", err, token2)
	}
	if got := append(first, second...); !reflect.DeepEqual(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}
