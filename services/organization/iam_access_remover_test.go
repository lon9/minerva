package organization_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/organization"
)

type fakeIAMPlatformClient struct {
	got *iamv1.RemovePrincipalFromOrganizationRequest
	err error
}

func (f *fakeIAMPlatformClient) RemovePrincipalFromOrganization(_ context.Context, in *iamv1.RemovePrincipalFromOrganizationRequest, _ ...grpc.CallOption) (*iamv1.RemovePrincipalFromOrganizationResponse, error) {
	f.got = in
	return &iamv1.RemovePrincipalFromOrganizationResponse{}, f.err
}

func TestIAMAccessRemover_RemovePrincipalAccess_CallsIAMAndReportsItsFailure(t *testing.T) {
	client := &fakeIAMPlatformClient{}
	r := organization.NewIAMAccessRemover(client)

	if err := r.RemovePrincipalAccess(context.Background(), "org-1", "user-1"); err != nil {
		t.Fatalf("RemovePrincipalAccess: %v", err)
	}
	if client.got.GetOrganizationId() != "org-1" || client.got.GetPrincipalId() != "user-1" {
		t.Fatalf("request = %v", client.got)
	}

	client.err = errors.New("iam down")
	if err := r.RemovePrincipalAccess(context.Background(), "org-1", "user-1"); err == nil {
		t.Fatal("want the IAM failure")
	}
}

func (f *fakeIAMPlatformClient) CheckUser(_ context.Context, in *iamv1.CheckUserRequest, _ ...grpc.CallOption) (*iamv1.CheckUserResponse, error) {
	return &iamv1.CheckUserResponse{IsUser: in.GetPrincipalId() == "user-1"}, f.err
}
