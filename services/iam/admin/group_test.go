package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeGroupStore is an in-memory double for the subset of
// *repo.GroupRepository admin.GroupService needs.
type fakeGroupStore struct {
	createID  string
	createErr error

	getByID map[string]repo.Group
	getErr  error

	listGroups []repo.Group
	listToken  string
	listErr    error
	listCalls  []fakeGroupListCall

	deletedID string
	deleteErr error

	affectedProjectIDs map[string][]string
	affectedErr        error
}

type fakeGroupListCall struct {
	projectID string
	pageSize  int
	pageToken string
}

func (f *fakeGroupStore) Create(_ context.Context, _, _ string) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	return f.createID, nil
}

func (f *fakeGroupStore) GetByID(_ context.Context, id string) (repo.Group, error) {
	if f.getErr != nil {
		return repo.Group{}, f.getErr
	}
	g, ok := f.getByID[id]
	if !ok {
		return repo.Group{}, repo.ErrNotFound
	}
	return g, nil
}

func (f *fakeGroupStore) List(_ context.Context, projectID string, pageSize int, pageToken string) ([]repo.Group, string, error) {
	f.listCalls = append(f.listCalls, fakeGroupListCall{projectID: projectID, pageSize: pageSize, pageToken: pageToken})
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listGroups, f.listToken, nil
}

func (f *fakeGroupStore) Delete(_ context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedID = id
	return nil
}

func (f *fakeGroupStore) AffectedProjectIDs(_ context.Context, groupID string) ([]string, error) {
	if f.affectedErr != nil {
		return nil, f.affectedErr
	}
	return f.affectedProjectIDs[groupID], nil
}

func TestGroupService_CreateReturnsTheCreatedGroup(t *testing.T) {
	// Arrange
	want := repo.Group{ID: "group-1", ProjectID: "project-1", Name: "engineering"}
	store := &fakeGroupStore{createID: "group-1", getByID: map[string]repo.Group{"group-1": want}}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	got, err := svc.Create(context.Background(), "project-1", "engineering")

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestGroupService_CreatePropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("duplicate name")
	store := &fakeGroupStore{createErr: wantErr}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	_, err := svc.Create(context.Background(), "project-1", "engineering")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestGroupService_GetReturnsTheRepositoryGroup(t *testing.T) {
	// Arrange
	want := repo.Group{ID: "group-1", ProjectID: "project-1", Name: "engineering"}
	store := &fakeGroupStore{getByID: map[string]repo.Group{"group-1": want}}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	got, err := svc.Get(context.Background(), "group-1")

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestGroupService_GetPropagatesNotFound(t *testing.T) {
	// Arrange
	store := &fakeGroupStore{getByID: map[string]repo.Group{}}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	_, err := svc.Get(context.Background(), "missing")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestGroupService_ListAppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	// Arrange: page_size is optional (proto3 int32 default 0), so an
	// unspecified/non-positive page_size must fall back to a server-chosen
	// default rather than requesting a 0-row page (AIP-158).
	store := &fakeGroupStore{}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 0, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if len(store.listCalls) != 1 {
		t.Fatalf("expected exactly one repository call, got %d", len(store.listCalls))
	}
	if store.listCalls[0].pageSize <= 0 {
		t.Fatalf("expected a positive default page size, got %d", store.listCalls[0].pageSize)
	}
}

func TestGroupService_ListClampsExcessivePageSizeToServerMax(t *testing.T) {
	// Arrange
	store := &fakeGroupStore{}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 1_000_000, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if got := store.listCalls[0].pageSize; got <= 0 || got >= 1_000_000 {
		t.Fatalf("expected the oversized page size to be clamped, got %d", got)
	}
}

func TestGroupService_ListPassesThroughProjectIDPageSizeAndToken(t *testing.T) {
	// Arrange
	store := &fakeGroupStore{}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 10, "page-token-1"); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	got := store.listCalls[0]
	if got.projectID != "project-1" || got.pageSize != 10 || got.pageToken != "page-token-1" {
		t.Fatalf("unexpected call: %+v", got)
	}
}

func TestGroupService_ListReturnsResultsAndNextPageToken(t *testing.T) {
	// Arrange
	want := []repo.Group{{ID: "group-1"}, {ID: "group-2"}}
	store := &fakeGroupStore{listGroups: want, listToken: "next-token"}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	got, nextPageToken, err := svc.List(context.Background(), "project-1", 10, "")

	// Assert
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if nextPageToken != "next-token" {
		t.Fatalf("got next_page_token %q, want next-token", nextPageToken)
	}
}

func TestGroupService_DeleteInvalidatesEveryAffectedProject(t *testing.T) {
	// Arrange: deleting a group changes the effective permissions of every
	// principal that was (transitively) a member, the same as removing each
	// member individually (design doc 6.5), so every project
	// AffectedProjectIDs resolves must be invalidated.
	store := &fakeGroupStore{
		affectedProjectIDs: map[string][]string{"group-1": {"project-a", "project-b"}},
	}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupService(store, cache)

	// Act
	err := svc.Delete(context.Background(), "group-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if store.deletedID != "group-1" {
		t.Fatalf("expected group-1 to be deleted, got %q", store.deletedID)
	}
	if len(cache.invalidated) != 2 {
		t.Fatalf("expected both affected projects to be invalidated, got %v", cache.invalidated)
	}
}

func TestGroupService_DeleteResolvesAffectedProjectsBeforeDeletingTheRow(t *testing.T) {
	// Arrange: AffectedProjectIDs walks the group's own row (and its
	// ancestors), so it must be resolved while the row still exists - after
	// Delete, GetByID(groupID) would fail.
	store := &fakeGroupStore{affectedErr: nil, affectedProjectIDs: map[string][]string{"group-1": {"project-a"}}}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupService(store, cache)

	// Act
	err := svc.Delete(context.Background(), "group-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if store.deletedID == "" {
		t.Fatal("expected the row to be deleted")
	}
}

func TestGroupService_DeletePropagatesResolveAffectedProjectsError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unreachable")
	store := &fakeGroupStore{affectedErr: wantErr}
	svc := admin.NewGroupService(store, newFakeCacheInvalidator())

	// Act
	err := svc.Delete(context.Background(), "group-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if store.deletedID != "" {
		t.Fatalf("expected the row not to be deleted when resolving affected projects fails, got deletedID=%q", store.deletedID)
	}
}

func TestGroupService_DeletePropagatesRepositoryErrorWithoutTouchingCache(t *testing.T) {
	// Arrange
	wantErr := errors.New("not found")
	store := &fakeGroupStore{deleteErr: wantErr}
	cache := newFakeCacheInvalidator()
	svc := admin.NewGroupService(store, cache)

	// Act
	err := svc.Delete(context.Background(), "group-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if len(cache.invalidated) != 0 {
		t.Fatalf("expected no cache invalidation after a failed delete, got %v", cache.invalidated)
	}
}

func TestGroupService_DeleteAttemptsEveryProjectEvenIfOneInvalidationFails(t *testing.T) {
	// Arrange: a Valkey failure on one affected project must not prevent the
	// hook from still attempting to invalidate the others.
	store := &fakeGroupStore{
		affectedProjectIDs: map[string][]string{"group-1": {"project-a", "project-b"}},
	}
	cache := newFakeCacheInvalidator()
	cache.errFor["project-a"] = errors.New("valkey down")
	svc := admin.NewGroupService(store, cache)

	// Act
	err := svc.Delete(context.Background(), "group-1")

	// Assert
	if err == nil {
		t.Fatal("expected the cache invalidation failure to be surfaced")
	}
	if len(cache.invalidated) != 2 {
		t.Fatalf("expected both project-a and project-b to be attempted despite project-a failing, got %v", cache.invalidated)
	}
}
