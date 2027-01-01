package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeUserReader is an in-memory double for the subset of
// *repo.UserRepository admin.UserService needs.
type fakeUserReader struct {
	getByID   map[string]repo.User
	getErr    error
	listUsers []repo.User
	listToken string
	listErr   error
	listCalls []fakeUserListCall

	byIDsCalledWith []string
	byIDsResult     []repo.User
}

type fakeUserListCall struct {
	pageSize  int
	pageToken string
}

func (f *fakeUserReader) GetByID(_ context.Context, id string) (repo.User, error) {
	if f.getErr != nil {
		return repo.User{}, f.getErr
	}
	u, ok := f.getByID[id]
	if !ok {
		return repo.User{}, repo.ErrNotFound
	}
	return u, nil
}

func (f *fakeUserReader) List(_ context.Context, pageSize int, pageToken string) ([]repo.User, string, error) {
	f.listCalls = append(f.listCalls, fakeUserListCall{pageSize: pageSize, pageToken: pageToken})
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listUsers, f.listToken, nil
}

func (f *fakeUserReader) GetByIDs(_ context.Context, ids []string) ([]repo.User, error) {
	f.byIDsCalledWith = ids
	return f.byIDsResult, nil
}

func TestUserService_ListUsersByIDsLooksUpOnlyWellFormedUUIDs(t *testing.T) {
	// Arrange: Organization Service stores principal ids as free-form text, so
	// one that is not a UUID must be skipped instead of failing the whole
	// listing (the users.id column is a uuid).
	const validID = "aa78bd72-7807-4ab5-944c-f277886a19f1"
	reader := &fakeUserReader{byIDsResult: []repo.User{{ID: validID, Email: "a@example.com"}}}
	svc := admin.NewUserService(reader)

	// Act
	got, err := svc.ListUsersByIDs(context.Background(), []string{validID, "not-a-uuid", ""})

	// Assert
	if err != nil {
		t.Fatalf("ListUsersByIDs: %v", err)
	}
	if len(reader.byIDsCalledWith) != 1 || reader.byIDsCalledWith[0] != validID {
		t.Fatalf("GetByIDs called with %v, want only [%s]", reader.byIDsCalledWith, validID)
	}
	if len(got) != 1 || got[0].ID != validID {
		t.Fatalf("got %+v, want the one user", got)
	}
}

func TestUserService_ListUsersByIDsSkipsTheRepositoryWhenNoIDIsUsable(t *testing.T) {
	// Arrange
	reader := &fakeUserReader{}
	svc := admin.NewUserService(reader)

	// Act
	got, err := svc.ListUsersByIDs(context.Background(), []string{"not-a-uuid"})

	// Assert
	if err != nil {
		t.Fatalf("ListUsersByIDs: %v", err)
	}
	if len(got) != 0 || reader.byIDsCalledWith != nil {
		t.Fatalf("got %+v, GetByIDs called with %v; want an empty result and no repository call", got, reader.byIDsCalledWith)
	}
}

func TestUserService_GetUserReturnsTheRepositoryUser(t *testing.T) {
	// Arrange: GetUser backs both the GetUser RPC (id from the request) and
	// the GetCurrentUser RPC (id resolved from the caller's verified JWT
	// principal_id) - both are the same lookup once an id is known.
	want := repo.User{ID: "user-1", Email: "alice@example.com"}
	reader := &fakeUserReader{getByID: map[string]repo.User{"user-1": want}}
	svc := admin.NewUserService(reader)

	// Act
	got, err := svc.GetUser(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestUserService_GetUserPropagatesNotFound(t *testing.T) {
	// Arrange
	reader := &fakeUserReader{getByID: map[string]repo.User{}}
	svc := admin.NewUserService(reader)

	// Act
	_, err := svc.GetUser(context.Background(), "missing")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestUserService_ListUsersAppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	// Arrange: ListUsersRequest.page_size is optional (proto3 int32 default
	// 0), so an unspecified/non-positive page_size must fall back to a
	// server-chosen default rather than requesting a 0-row page (AIP-158).
	reader := &fakeUserReader{}
	svc := admin.NewUserService(reader)

	// Act
	if _, _, err := svc.ListUsers(context.Background(), 0, ""); err != nil {
		t.Fatalf("ListUsers: %v", err)
	}

	// Assert
	if len(reader.listCalls) != 1 {
		t.Fatalf("expected exactly one repository call, got %d", len(reader.listCalls))
	}
	if reader.listCalls[0].pageSize <= 0 {
		t.Fatalf("expected a positive default page size, got %d", reader.listCalls[0].pageSize)
	}
}

func TestUserService_ListUsersClampsExcessivePageSizeToServerMax(t *testing.T) {
	// Arrange: AIP-158 servers must cap an excessively large page_size
	// rather than error or serve it unbounded.
	reader := &fakeUserReader{}
	svc := admin.NewUserService(reader)

	// Act
	if _, _, err := svc.ListUsers(context.Background(), 1_000_000, ""); err != nil {
		t.Fatalf("ListUsers: %v", err)
	}

	// Assert
	if len(reader.listCalls) != 1 {
		t.Fatalf("expected exactly one repository call, got %d", len(reader.listCalls))
	}
	if got := reader.listCalls[0].pageSize; got <= 0 || got >= 1_000_000 {
		t.Fatalf("expected the oversized page size to be clamped, got %d", got)
	}
}

func TestUserService_ListUsersPassesThroughAnInRangePageSizeAndToken(t *testing.T) {
	// Arrange
	reader := &fakeUserReader{}
	svc := admin.NewUserService(reader)

	// Act
	if _, _, err := svc.ListUsers(context.Background(), 10, "page-token-1"); err != nil {
		t.Fatalf("ListUsers: %v", err)
	}

	// Assert
	if len(reader.listCalls) != 1 {
		t.Fatalf("expected exactly one repository call, got %d", len(reader.listCalls))
	}
	if got := reader.listCalls[0]; got.pageSize != 10 || got.pageToken != "page-token-1" {
		t.Fatalf("expected page size 10 and token page-token-1 to pass through unchanged, got %+v", got)
	}
}

func TestUserService_ListUsersReturnsResultsAndNextPageToken(t *testing.T) {
	// Arrange
	want := []repo.User{{ID: "user-1"}, {ID: "user-2"}}
	reader := &fakeUserReader{listUsers: want, listToken: "next-token"}
	svc := admin.NewUserService(reader)

	// Act
	got, nextPageToken, err := svc.ListUsers(context.Background(), 10, "")

	// Assert
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if nextPageToken != "next-token" {
		t.Fatalf("got next_page_token %q, want next-token", nextPageToken)
	}
}

func TestUserService_ListUsersPropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("query failed")
	reader := &fakeUserReader{listErr: wantErr}
	svc := admin.NewUserService(reader)

	// Act
	_, _, err := svc.ListUsers(context.Background(), 10, "")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}
