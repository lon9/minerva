package projectrepo_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

// platformOrganizationID is the reserved fixed id the seeded internal
// Project's organization_id is seeded to by
// db/project/migrations/000003 (ADR-0058's 2026-09-25 追記) - not a real
// Organization Service row yet (Phase 6), but a stable constant this
// package's own tests can assert against.
const platformOrganizationID = "00000000-0000-0000-0000-000000000001"

const internalProjectID = "00000000-0000-0000-0000-000000000000"

func TestProjectRepository_CreateGetDelete(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	created, err := projects.Create(ctx, "my-app", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == "" {
		t.Fatalf("created.ID is empty")
	}
	if created.Name != "my-app" || created.CreatedBy != "user-1" || created.OrganizationID != "org-1" {
		t.Fatalf("created = %+v, want name=my-app created_by=user-1 organization_id=org-1", created)
	}

	got, err := projects.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != created {
		t.Fatalf("get = %+v, want %+v", got, created)
	}

	if err := projects.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	_, err = projects.Get(ctx, created.ID)
	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("get after delete err = %v, want ErrNotFound", err)
	}
}

func TestProjectRepository_GetReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	_, err := projects.Get(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestProjectRepository_DeleteReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	err := projects.Delete(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, projectrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestProjectRepository_ListReturnsAllPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	const total = 5
	want := make(map[string]bool, total)
	for i := range total {
		created, err := projects.Create(ctx, fmt.Sprintf("proj-%d", i), "user-1", "org-1")
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		want[created.ID] = true
	}

	seen := map[string]int{}
	pageToken := ""
	for {
		// Filtered to "org-1" only (ADR-0058 Decision 5): the seeded
		// internal Project belongs to platformOrganizationID, a different
		// organization, so it never appears in this page set and `seen`'s
		// size is exactly `total`, unlike before organization filtering
		// existed.
		page, next, err := projects.List(ctx, []string{"org-1"}, 2, pageToken)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		for _, p := range page {
			seen[p.ID]++
		}
		if next == "" {
			break
		}
		pageToken = next
	}

	for id, count := range seen {
		if count > 1 {
			t.Fatalf("project %s appeared %d times across pages, want at most once (duplicate)", id, count)
		}
	}
	for id := range want {
		if seen[id] != 1 {
			t.Fatalf("missing project %s across pages", id)
		}
	}
}

// TestProjectRepository_List_FiltersToRequestedOrganizationIDs covers
// ADR-0058 Decision 5: List no longer returns every Project unconditionally
// (project-service-design.md 5章/8章's former YAGNI placeholder) - it is
// scoped to whatever organization_ids the caller (Project Service's
// ListProjects, via OrganizationPlatformAdminService.
// ListOrganizationIDsForPrincipal) passes in.
func TestProjectRepository_List_FiltersToRequestedOrganizationIDs(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	inOrg1, err := projects.Create(ctx, "in-org-1", "user-1", "org-1")
	if err != nil {
		t.Fatalf("create in-org-1: %v", err)
	}
	inOrg2, err := projects.Create(ctx, "in-org-2", "user-1", "org-2")
	if err != nil {
		t.Fatalf("create in-org-2: %v", err)
	}

	page, _, err := projects.List(ctx, []string{"org-1"}, 50, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var gotIDs []string
	for _, p := range page {
		gotIDs = append(gotIDs, p.ID)
	}
	foundOrg1, foundOrg2 := false, false
	for _, id := range gotIDs {
		if id == inOrg1.ID {
			foundOrg1 = true
		}
		if id == inOrg2.ID {
			foundOrg2 = true
		}
	}
	if !foundOrg1 {
		t.Fatalf("List(org-1) did not include %s (org-1's own project)", inOrg1.ID)
	}
	if foundOrg2 {
		t.Fatalf("List(org-1) included %s (org-2's project), want it excluded", inOrg2.ID)
	}
}

// TestProjectRepository_List_ReturnsEmptyForNoOrganizationIDs covers the
// fail-closed default (ADR-0058's 2026-09-25 追記): a caller belonging to no
// Organization sees no Projects at all, not every Project.
func TestProjectRepository_List_ReturnsEmptyForNoOrganizationIDs(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	if _, err := projects.Create(ctx, "proj", "user-1", "org-1"); err != nil {
		t.Fatalf("create: %v", err)
	}

	page, _, err := projects.List(ctx, nil, 50, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page) != 0 {
		t.Fatalf("List(nil organization_ids) = %d projects, want 0", len(page))
	}
}

// TestProjectRepository_List_ExcludesInternalProjectUnlessPlatformOrganizationRequested
// resolves ADR-0025's 2026-09-22 追記 (the seeded internal Project's fixed
// id/name being exposed to every tenant's ListProjects result): it is now
// only visible to a caller whose organization_ids includes
// platformOrganizationID, which no ordinary tenant belongs to.
func TestProjectRepository_List_ExcludesInternalProjectUnlessPlatformOrganizationRequested(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(pool)

	ordinary, _, err := projects.List(ctx, []string{"org-1"}, 50, "")
	if err != nil {
		t.Fatalf("list(org-1): %v", err)
	}
	for _, p := range ordinary {
		if p.ID == internalProjectID {
			t.Fatalf("List(org-1) included the internal project %s, want it excluded", internalProjectID)
		}
	}

	platform, _, err := projects.List(ctx, []string{platformOrganizationID}, 50, "")
	if err != nil {
		t.Fatalf("list(platformOrganizationID): %v", err)
	}
	for _, p := range platform {
		if p.ID == internalProjectID {
			return
		}
	}
	t.Fatalf("List(platformOrganizationID) did not include the internal project %s, want it included", internalProjectID)
}
