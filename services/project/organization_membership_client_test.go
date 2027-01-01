package project_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/project"
)

// fakeOrganizationPlatformAdminClient is an in-memory double for the subset
// of organizationv1.OrganizationPlatformAdminServiceClient
// *project.OrganizationMembershipClient needs.
type fakeOrganizationPlatformAdminClient struct {
	checkMembershipResult bool
	checkMembershipErr    error
	gotCheckReq           *organizationv1.CheckMembershipRequest

	listOrgIDsResult []string
	listOrgIDsErr    error
	gotListReq       *organizationv1.ListOrganizationIDsForPrincipalRequest
}

func (f *fakeOrganizationPlatformAdminClient) CheckMembership(_ context.Context, in *organizationv1.CheckMembershipRequest, _ ...grpc.CallOption) (*organizationv1.CheckMembershipResponse, error) {
	f.gotCheckReq = in
	if f.checkMembershipErr != nil {
		return nil, f.checkMembershipErr
	}
	return &organizationv1.CheckMembershipResponse{IsMember: f.checkMembershipResult}, nil
}

func (f *fakeOrganizationPlatformAdminClient) ListOrganizationIDsForPrincipal(_ context.Context, in *organizationv1.ListOrganizationIDsForPrincipalRequest, _ ...grpc.CallOption) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error) {
	f.gotListReq = in
	if f.listOrgIDsErr != nil {
		return nil, f.listOrgIDsErr
	}
	return &organizationv1.ListOrganizationIDsForPrincipalResponse{OrganizationIds: f.listOrgIDsResult}, nil
}

func TestOrganizationMembershipClient_CheckMembership_CallsClientAndReturnsResult(t *testing.T) {
	// Arrange
	client := &fakeOrganizationPlatformAdminClient{checkMembershipResult: true}
	members := project.NewOrganizationMembershipClient(client)

	// Act
	isMember, err := members.CheckMembership(context.Background(), "org-1", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}
	if !isMember {
		t.Fatalf("isMember = false, want true")
	}
	if client.gotCheckReq.GetOrganizationId() != "org-1" || client.gotCheckReq.GetPrincipalId() != "user-1" {
		t.Fatalf("request = %+v, want organization_id=org-1 principal_id=user-1", client.gotCheckReq)
	}
}

func TestOrganizationMembershipClient_CheckMembership_PropagatesClientError(t *testing.T) {
	// Arrange
	wantErr := errors.New("organization service unreachable")
	client := &fakeOrganizationPlatformAdminClient{checkMembershipErr: wantErr}
	members := project.NewOrganizationMembershipClient(client)

	// Act
	_, err := members.CheckMembership(context.Background(), "org-1", "user-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
}

func TestOrganizationMembershipClient_ListOrganizationIDsForPrincipal_CallsClientAndReturnsResult(t *testing.T) {
	// Arrange
	client := &fakeOrganizationPlatformAdminClient{listOrgIDsResult: []string{"org-1", "org-2"}}
	members := project.NewOrganizationMembershipClient(client)

	// Act
	ids, err := members.ListOrganizationIDsForPrincipal(context.Background(), "user-1")

	// Assert
	if err != nil {
		t.Fatalf("ListOrganizationIDsForPrincipal: %v", err)
	}
	if len(ids) != 2 || ids[0] != "org-1" || ids[1] != "org-2" {
		t.Fatalf("ids = %v, want [org-1 org-2]", ids)
	}
	if client.gotListReq.GetPrincipalId() != "user-1" {
		t.Fatalf("request = %+v, want principal_id=user-1", client.gotListReq)
	}
}

func TestOrganizationMembershipClient_ListOrganizationIDsForPrincipal_PropagatesClientError(t *testing.T) {
	// Arrange
	wantErr := errors.New("organization service unreachable")
	client := &fakeOrganizationPlatformAdminClient{listOrgIDsErr: wantErr}
	members := project.NewOrganizationMembershipClient(client)

	// Act
	_, err := members.ListOrganizationIDsForPrincipal(context.Background(), "user-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want it to wrap %v", err, wantErr)
	}
}
