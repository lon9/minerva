package admin_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeOrganizationPlatformAdminClient struct {
	err error

	gotPrincipalID string
	callCount      int
}

func (f *fakeOrganizationPlatformAdminClient) EnsurePlatformOrganizationMembership(_ context.Context, in *organizationv1.EnsurePlatformOrganizationMembershipRequest, _ ...grpc.CallOption) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error) {
	f.gotPrincipalID = in.GetPrincipalId()
	f.callCount++
	return &organizationv1.EnsurePlatformOrganizationMembershipResponse{}, f.err
}

func TestPlatformOrganizationMembershipService_Grant_CallsEnsurePlatformOrganizationMembershipWithTheUserID(t *testing.T) {
	// Arrange
	client := &fakeOrganizationPlatformAdminClient{}
	s := admin.NewPlatformOrganizationMembershipService(client)

	// Act
	err := s.Grant(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if client.gotPrincipalID != "user-1" {
		t.Fatalf("EnsurePlatformOrganizationMembership principal_id = %q, want user-1", client.gotPrincipalID)
	}
	if client.callCount != 1 {
		t.Fatalf("EnsurePlatformOrganizationMembership called %d times, want 1", client.callCount)
	}
}

func TestPlatformOrganizationMembershipService_Grant_PropagatesClientErrors(t *testing.T) {
	// Arrange
	wantErr := errors.New("organization service unavailable")
	client := &fakeOrganizationPlatformAdminClient{err: wantErr}
	s := admin.NewPlatformOrganizationMembershipService(client)

	// Act
	err := s.Grant(context.Background(), "user-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("Grant error = %v, want %v", err, wantErr)
	}
}

type fakeOrganizationMembersClient struct {
	isMember bool
	ids      []string
	next     string
	err      error

	checkReq *organizationv1.CheckMembershipRequest
	listReq  *organizationv1.ListMemberPrincipalIDsRequest
}

func (f *fakeOrganizationMembersClient) CheckMembership(_ context.Context, in *organizationv1.CheckMembershipRequest, _ ...grpc.CallOption) (*organizationv1.CheckMembershipResponse, error) {
	f.checkReq = in
	return &organizationv1.CheckMembershipResponse{IsMember: f.isMember}, f.err
}

func (f *fakeOrganizationMembersClient) ListMemberPrincipalIDs(_ context.Context, in *organizationv1.ListMemberPrincipalIDsRequest, _ ...grpc.CallOption) (*organizationv1.ListMemberPrincipalIDsResponse, error) {
	f.listReq = in
	return &organizationv1.ListMemberPrincipalIDsResponse{PrincipalIds: f.ids, NextPageToken: f.next}, f.err
}

func TestOrganizationMemberDirectory_CheckMembership_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	client := &fakeOrganizationMembersClient{isMember: true}
	d := admin.NewOrganizationMemberDirectory(client)

	// Act
	isMember, err := d.CheckMembership(context.Background(), "org-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}
	if !isMember {
		t.Fatal("is_member = false, want true")
	}
	if client.checkReq.GetOrganizationId() != "org-1" || client.checkReq.GetPrincipalId() != "user-1" {
		t.Fatalf("request = %v, want org-1/user-1", client.checkReq)
	}
}

func TestOrganizationMemberDirectory_ListMemberPrincipalIDs_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	client := &fakeOrganizationMembersClient{ids: []string{"user-1", "user-2"}, next: "tok"}
	d := admin.NewOrganizationMemberDirectory(client)

	// Act
	ids, next, err := d.ListMemberPrincipalIDs(context.Background(), "org-1", 25, "cur")

	// Assert
	if err != nil {
		t.Fatalf("ListMemberPrincipalIDs: %v", err)
	}
	if len(ids) != 2 || next != "tok" {
		t.Fatalf("got (%v, %q), want ([user-1 user-2], tok)", ids, next)
	}
	if client.listReq.GetOrganizationId() != "org-1" || client.listReq.GetPageSize() != 25 || client.listReq.GetPageToken() != "cur" {
		t.Fatalf("request = %v, want org-1/25/cur", client.listReq)
	}
}

func TestOrganizationMemberDirectory_WrapsClientErrors(t *testing.T) {
	// Arrange
	boom := errors.New("boom")
	d := admin.NewOrganizationMemberDirectory(&fakeOrganizationMembersClient{err: boom})

	// Act
	_, checkErr := d.CheckMembership(context.Background(), "org-1", "user-1")
	_, _, listErr := d.ListMemberPrincipalIDs(context.Background(), "org-1", 10, "")

	// Assert
	if !errors.Is(checkErr, boom) || !errors.Is(listErr, boom) {
		t.Fatalf("errors = (%v, %v), want both to wrap boom", checkErr, listErr)
	}
}
