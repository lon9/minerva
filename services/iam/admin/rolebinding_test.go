package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeRoleBindingWriter is an in-memory double for the subset of
// *repo.RoleBindingRepository admin.RoleBindingService needs, so the
// cache-invalidation hook (design doc 6.5) can be unit tested without a
// database.
type fakeRoleBindingWriter struct {
	created   []rbac.RoleBinding
	createID  string
	createErr error

	getResult repo.RoleBinding
	getErr    error
	gotGetID  string

	deletedID  string
	deleteProj string
	deleteErr  error

	listBindings []repo.RoleBinding
	listToken    string
	listErr      error
	listCalls    []fakeRoleBindingListCall
}

type fakeRoleBindingListCall struct {
	projectID string
	pageSize  int
	pageToken string
}

func (f *fakeRoleBindingWriter) Create(_ context.Context, binding rbac.RoleBinding) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	f.created = append(f.created, binding)
	return f.createID, nil
}

func (f *fakeRoleBindingWriter) GetByID(_ context.Context, id string) (repo.RoleBinding, error) {
	f.gotGetID = id
	if f.getErr != nil {
		return repo.RoleBinding{}, f.getErr
	}
	return f.getResult, nil
}

func (f *fakeRoleBindingWriter) Delete(_ context.Context, id string) (string, error) {
	if f.deleteErr != nil {
		return "", f.deleteErr
	}
	f.deletedID = id
	return f.deleteProj, nil
}

func (f *fakeRoleBindingWriter) List(_ context.Context, projectID string, pageSize int, pageToken string) ([]repo.RoleBinding, string, error) {
	f.listCalls = append(f.listCalls, fakeRoleBindingListCall{projectID: projectID, pageSize: pageSize, pageToken: pageToken})
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listBindings, f.listToken, nil
}

func (f *fakeRoleBindingWriter) ListByPrincipal(context.Context, string, rbac.Principal) ([]rbac.RoleBinding, error) {
	return nil, nil
}

// fakeCacheInvalidator is an in-memory double for the L2 effective-
// permissions cache's InvalidateProject method (db/cache), recording every
// project_id it was asked to invalidate.
type fakeCacheInvalidator struct {
	invalidated []string
	errFor      map[string]error
}

func newFakeCacheInvalidator() *fakeCacheInvalidator {
	return &fakeCacheInvalidator{errFor: map[string]error{}}
}

func (f *fakeCacheInvalidator) InvalidateProject(_ context.Context, projectID string) error {
	f.invalidated = append(f.invalidated, projectID)
	return f.errFor[projectID]
}

func TestRoleBindingService_CreateInvalidatesTheBindingsProject(t *testing.T) {
	// Arrange
	writer := &fakeRoleBindingWriter{createID: "binding-1"}
	cache := newFakeCacheInvalidator()
	svc := admin.NewRoleBindingService(writer, cache)
	binding := rbac.RoleBinding{
		ProjectID: "project-a",
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"},
		RoleID:    "role-1",
	}

	// Act
	id, err := svc.Create(context.Background(), binding)

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "binding-1" {
		t.Fatalf("got id %q, want binding-1", id)
	}
	if len(writer.created) != 1 || writer.created[0] != binding {
		t.Fatalf("unexpected writes: %+v", writer.created)
	}
	if len(cache.invalidated) != 1 || cache.invalidated[0] != "project-a" {
		t.Fatalf("expected project-a to be invalidated exactly once, got %v", cache.invalidated)
	}
}

func TestRoleBindingService_CreatePropagatesRepositoryErrorWithoutTouchingCache(t *testing.T) {
	// Arrange
	wantErr := errors.New("insert failed")
	writer := &fakeRoleBindingWriter{createErr: wantErr}
	cache := newFakeCacheInvalidator()
	svc := admin.NewRoleBindingService(writer, cache)

	// Act
	_, err := svc.Create(context.Background(), rbac.RoleBinding{ProjectID: "project-a"})

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if len(cache.invalidated) != 0 {
		t.Fatalf("expected no cache invalidation after a failed write, got %v", cache.invalidated)
	}
}

func TestRoleBindingService_CreateReturnsIDAndErrorWhenCacheInvalidationFails(t *testing.T) {
	// Arrange: the write already committed, so the id is still meaningful -
	// the caller should be told invalidation failed rather than have the
	// error silently swallowed, since a stale allow-list has no TTL to
	// eventually correct itself (design doc 6.5).
	writer := &fakeRoleBindingWriter{createID: "binding-1"}
	cache := newFakeCacheInvalidator()
	cache.errFor["project-a"] = errors.New("valkey down")
	svc := admin.NewRoleBindingService(writer, cache)

	// Act
	id, err := svc.Create(context.Background(), rbac.RoleBinding{ProjectID: "project-a"})

	// Assert
	if err == nil {
		t.Fatal("expected the cache invalidation failure to be surfaced")
	}
	if id != "binding-1" {
		t.Fatalf("expected the id from the successful write to still be returned, got %q", id)
	}
}

func TestRoleBindingService_DeleteInvalidatesTheDeletedBindingsProject(t *testing.T) {
	// Arrange
	writer := &fakeRoleBindingWriter{deleteProj: "project-b"}
	cache := newFakeCacheInvalidator()
	svc := admin.NewRoleBindingService(writer, cache)

	// Act
	err := svc.Delete(context.Background(), "binding-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if writer.deletedID != "binding-1" {
		t.Fatalf("got deleted id %q, want binding-1", writer.deletedID)
	}
	if len(cache.invalidated) != 1 || cache.invalidated[0] != "project-b" {
		t.Fatalf("expected project-b to be invalidated exactly once, got %v", cache.invalidated)
	}
}

func TestRoleBindingService_DeletePropagatesRepositoryErrorWithoutTouchingCache(t *testing.T) {
	// Arrange
	wantErr := errors.New("not found")
	writer := &fakeRoleBindingWriter{deleteErr: wantErr}
	cache := newFakeCacheInvalidator()
	svc := admin.NewRoleBindingService(writer, cache)

	// Act
	err := svc.Delete(context.Background(), "binding-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
	if len(cache.invalidated) != 0 {
		t.Fatalf("expected no cache invalidation after a failed delete, got %v", cache.invalidated)
	}
}

func TestRoleBindingService_DeleteReturnsErrorWhenCacheInvalidationFails(t *testing.T) {
	// Arrange
	writer := &fakeRoleBindingWriter{deleteProj: "project-b"}
	cache := newFakeCacheInvalidator()
	cache.errFor["project-b"] = errors.New("valkey down")
	svc := admin.NewRoleBindingService(writer, cache)

	// Act
	err := svc.Delete(context.Background(), "binding-1")

	// Assert
	if err == nil {
		t.Fatal("expected the cache invalidation failure to be surfaced")
	}
}

func TestRoleBindingService_ListPassesThroughProjectIDPageSizeAndToken(t *testing.T) {
	// Arrange
	writer := &fakeRoleBindingWriter{}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-a", 10, "page-token-1"); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	got := writer.listCalls[0]
	if got.projectID != "project-a" || got.pageSize != 10 || got.pageToken != "page-token-1" {
		t.Fatalf("unexpected call: %+v", got)
	}
}

func TestRoleBindingService_ListAppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	// Arrange
	writer := &fakeRoleBindingWriter{}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-a", 0, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if got := writer.listCalls[0].pageSize; got <= 0 {
		t.Fatalf("expected a positive default page size, got %d", got)
	}
}

func TestRoleBindingService_ListClampsExcessivePageSizeToServerMax(t *testing.T) {
	// Arrange
	writer := &fakeRoleBindingWriter{}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-a", 1_000_000, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if got := writer.listCalls[0].pageSize; got <= 0 || got >= 1_000_000 {
		t.Fatalf("expected the oversized page size to be clamped, got %d", got)
	}
}

func TestRoleBindingService_ListReturnsResultsAndNextPageToken(t *testing.T) {
	// Arrange
	want := []repo.RoleBinding{{ID: "binding-1"}, {ID: "binding-2"}}
	writer := &fakeRoleBindingWriter{listBindings: want, listToken: "next-token"}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	got, nextPageToken, err := svc.List(context.Background(), "project-a", 10, "")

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

func TestRoleBindingService_ListPropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("query failed")
	writer := &fakeRoleBindingWriter{listErr: wantErr}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	_, _, err := svc.List(context.Background(), "project-a", 10, "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestRoleBindingService_GetReturnsTheBindingByID(t *testing.T) {
	// Arrange
	want := repo.RoleBinding{ID: "binding-1", ProjectID: "project-a", RoleID: "role-1"}
	writer := &fakeRoleBindingWriter{getResult: want}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	got, err := svc.Get(context.Background(), "binding-1")

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != want {
		t.Fatalf("Get = %+v, want %+v", got, want)
	}
	if writer.gotGetID != "binding-1" {
		t.Fatalf("GetByID called with %q, want binding-1", writer.gotGetID)
	}
}

func TestRoleBindingService_GetPropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("not found")
	writer := &fakeRoleBindingWriter{getErr: wantErr}
	svc := admin.NewRoleBindingService(writer, newFakeCacheInvalidator())

	// Act
	_, err := svc.Get(context.Background(), "binding-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}
