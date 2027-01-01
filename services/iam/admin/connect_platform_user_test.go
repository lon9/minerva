package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakePlatformUsers stands in for *admin.UserService's unscoped listing.
type fakePlatformUsers struct {
	pageSize  int
	pageToken string
	users     []repo.User
	next      string
	getErr    error
}

func (f *fakePlatformUsers) GetUser(_ context.Context, id string) (repo.User, error) {
	if f.getErr != nil {
		return repo.User{}, f.getErr
	}
	for _, u := range f.users {
		if u.ID == id {
			return u, nil
		}
	}
	return repo.User{}, repo.ErrNotFound
}

func (f *fakePlatformUsers) ListUsers(_ context.Context, pageSize int, pageToken string) ([]repo.User, string, error) {
	f.pageSize, f.pageToken = pageSize, pageToken
	return f.users, f.next, nil
}

func newUserListingPlatformServer(users *fakePlatformUsers) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{}, admin.WithPlatformUsers(users))
}

func TestPlatformServer_ListAllUsers_ReturnsEveryUserToAnOperator(t *testing.T) {
	// Arrange
	users := &fakePlatformUsers{
		users: []repo.User{{ID: "u1", Email: "a@example.com"}, {ID: "u2", Email: "b@example.com"}},
		next:  "next-token",
	}
	s := newUserListingPlatformServer(users)

	// Act
	resp, err := s.ListAllUsers(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListAllUsersRequest{PageSize: 10, PageToken: "cur"})))

	// Assert
	if err != nil {
		t.Fatalf("ListAllUsers: %v", err)
	}
	if users.pageSize != 10 || users.pageToken != "cur" {
		t.Fatalf("ListUsers called with (%d, %q), want (10, cur)", users.pageSize, users.pageToken)
	}
	if len(resp.GetUsers()) != 2 || resp.GetNextPageToken() != "next-token" {
		t.Fatalf("resp = %+v, want 2 users and next_page_token=next-token", resp)
	}
}

func TestPlatformServer_ListAllUsers_DeniesACallerWhoIsNotAnOperator(t *testing.T) {
	// Arrange
	users := &fakePlatformUsers{users: []repo.User{{ID: "u1", Email: "a@example.com"}}}
	s := newUserListingPlatformServer(users)

	// Act
	_, err := s.ListAllUsers(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListAllUsersRequest{})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
	if users.pageSize != 0 {
		t.Fatal("users were listed for a non-operator caller")
	}
}

func TestPlatformServer_ListAllUsers_IsUnimplementedWhenUsersAreNotWired(t *testing.T) {
	// Arrange
	s := admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{})

	// Act
	_, err := s.ListAllUsers(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListAllUsersRequest{})))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want CodeUnimplemented", connect.CodeOf(err))
	}
}
