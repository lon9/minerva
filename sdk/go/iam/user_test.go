package iam_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockUserServer struct {
	iamv1.UnimplementedIamAdminServiceServer
	getCurrentUser func(context.Context, *iamv1.GetCurrentUserRequest) (*iamv1.User, error)
	listUsers      func(context.Context, *iamv1.ListUsersRequest) (*iamv1.ListUsersResponse, error)
}

func (m *mockUserServer) GetCurrentUser(ctx context.Context, req *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
	return m.getCurrentUser(ctx, req)
}

func (m *mockUserServer) ListUsers(ctx context.Context, req *iamv1.ListUsersRequest) (*iamv1.ListUsersResponse, error) {
	return m.listUsers(ctx, req)
}

func TestGetCurrentUser_ReturnsServerResult(t *testing.T) {
	// Arrange
	want := &iamv1.User{UserId: "u1", Email: "a@example.com"}
	mock := &mockUserServer{
		getCurrentUser: func(context.Context, *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
			return want, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	got, err := client.GetCurrentUser(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("GetCurrentUser: %v", err)
	}
	if got.UserId != want.UserId || got.Email != want.Email {
		t.Errorf("GetCurrentUser() = %+v, want %+v", got, want)
	}
}

func TestGetCurrentUser_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockUserServer{
		getCurrentUser: func(context.Context, *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
			return nil, status.Error(codes.Unauthenticated, "no token")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	_, err := client.GetCurrentUser(context.Background())

	// Assert
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("status.Code(err) = %v, want Unauthenticated", status.Code(err))
	}
}

func TestListUsers_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*iamv1.ListUsersResponse{
		"":      {Users: []*iamv1.User{{UserId: "u1"}, {UserId: "u2"}}, NextPageToken: "page2"},
		"page2": {Users: []*iamv1.User{{UserId: "u3"}}, NextPageToken: ""},
	}
	mock := &mockUserServer{
		listUsers: func(_ context.Context, req *iamv1.ListUsersRequest) (*iamv1.ListUsersResponse, error) {
			if req.OrganizationId != "org-1" {
				return nil, errors.New("organization_id not forwarded")
			}
			resp, ok := pages[req.PageToken]
			if !ok {
				return nil, errors.New("unexpected page token")
			}
			return resp, nil
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var ids []string
	for u, err := range client.ListUsers(context.Background(), "org-1") {
		if err != nil {
			t.Fatalf("ListUsers: %v", err)
		}
		ids = append(ids, u.UserId)
	}

	// Assert
	want := []string{"u1", "u2", "u3"}
	if len(ids) != len(want) {
		t.Fatalf("ListUsers() yielded %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("ListUsers()[%d] = %q, want %q", i, ids[i], want[i])
		}
	}
}

func TestListUsers_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockUserServer{
		listUsers: func(context.Context, *iamv1.ListUsersRequest) (*iamv1.ListUsersResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock, nil)

	// Act
	var gotErr error
	for _, err := range client.ListUsers(context.Background(), "org-1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}
