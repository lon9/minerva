package organizationrepo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/organization/dbtest"
	"github.com/lon9/minerva/db/organizationrepo"
)

func TestOrganizationRepository_CreateGet(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	created, err := organizations.Create(ctx, "acme", "user-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == "" {
		t.Fatalf("created.ID is empty")
	}
	if created.Name != "acme" || created.CreatedBy != "user-1" {
		t.Fatalf("created = %+v, want name=acme created_by=user-1", created)
	}

	got, err := organizations.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != created {
		t.Fatalf("get = %+v, want %+v", got, created)
	}
}

func TestOrganizationRepository_GetReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	_, err := organizations.Get(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, organizationrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestOrganizationRepository_ListReturnsAllPagesWithoutDuplicatesOrGaps(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	const total = 5
	want := make(map[string]bool, total)
	for range total {
		created, err := organizations.Create(ctx, "org", "user-1")
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		want[created.ID] = true
	}

	seen := map[string]int{}
	pageToken := ""
	for {
		page, next, err := organizations.List(ctx, 2, pageToken)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		for _, o := range page {
			seen[o.ID]++
		}
		if next == "" {
			break
		}
		pageToken = next
	}

	for id, count := range seen {
		if count > 1 {
			t.Fatalf("organization %s appeared %d times across pages, want at most once (duplicate)", id, count)
		}
	}
	for id := range want {
		if seen[id] != 1 {
			t.Fatalf("missing organization %s across pages", id)
		}
	}
}

// TestOrganizationRepository_ListFiltersByIDs exercises the filter List will
// need for the Service layer's ListOrganizations (design doc 3.1節: callers
// only ever see the Organizations they are a member of, never every row -
// unlike projectrepo.List's deliberate "no per-caller filtering" - so List
// takes an explicit set of ids to restrict to, resolved by the Service layer
// from organization_members).
func TestOrganizationRepository_ListFiltersByIDs(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	included, err := organizations.Create(ctx, "included", "user-1")
	if err != nil {
		t.Fatalf("create included: %v", err)
	}
	excluded, err := organizations.Create(ctx, "excluded", "user-1")
	if err != nil {
		t.Fatalf("create excluded: %v", err)
	}

	page, _, err := organizations.ListByIDs(ctx, []string{included.ID}, 50, "")
	if err != nil {
		t.Fatalf("list by ids: %v", err)
	}
	if len(page) != 1 || page[0].ID != included.ID {
		t.Fatalf("page = %+v, want only %s", page, included.ID)
	}
	for _, o := range page {
		if o.ID == excluded.ID {
			t.Fatalf("ListByIDs returned excluded organization %s", excluded.ID)
		}
	}
}

// TestOrganizationRepository_Delete: services/organization's Service.CreateOrganization
// (Phase 2) compensates by deleting the just-created organizations row if
// granting the creator owner membership fails - mirroring
// project_service.go's CreateProject/projectrepo.Delete pattern.
func TestOrganizationRepository_Delete(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	created, err := organizations.Create(ctx, "acme", "user-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := organizations.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	_, err = organizations.Get(ctx, created.ID)
	if !errors.Is(err, organizationrepo.ErrNotFound) {
		t.Fatalf("get after delete err = %v, want ErrNotFound", err)
	}
}

func TestOrganizationRepository_DeleteReturnsErrNotFoundForMissingID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	err := organizations.Delete(ctx, "00000000-0000-0000-0000-000000000099")
	if !errors.Is(err, organizationrepo.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestOrganizationRepository_ListByIDsReturnsEmptyForEmptyIDs(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)

	if _, err := organizations.Create(ctx, "org", "user-1"); err != nil {
		t.Fatalf("create: %v", err)
	}

	page, next, err := organizations.ListByIDs(ctx, nil, 50, "")
	if err != nil {
		t.Fatalf("list by ids: %v", err)
	}
	if len(page) != 0 || next != "" {
		t.Fatalf("page = %+v next = %q, want empty for empty ids", page, next)
	}
}

func TestOrganizationRepository_CreateWithOwnerMakesBothOnce(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	organizations := organizationrepo.NewOrganizationRepository(pool)
	members := organizationrepo.NewMemberRepository(pool)
	const id = "0b7c2f0e-6f2b-4c55-9a0e-2b1f8f6f6a11"

	o, err := organizations.CreateWithOwner(ctx, id, "acme", "owner-1")
	if err != nil || o.ID != id {
		t.Fatalf("create = %+v, %v", o, err)
	}
	m, err := members.GetMember(ctx, id, "owner-1")
	if err != nil || m.Role != "owner" {
		t.Fatalf("member = %+v, %v", m, err)
	}
	if _, err := organizations.CreateWithOwner(ctx, id, "acme", "owner-1"); !errors.Is(err, organizationrepo.ErrOrganizationExists) {
		t.Fatalf("repeat err = %v", err)
	}
}
