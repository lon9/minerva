package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeAccessAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	listedProject string
	approvedID    string
	rejectedID    string
}

func (f *fakeAccessAdmin) ListPermissions(context.Context, *iamv1.ListPermissionsRequest) (*iamv1.ListPermissionsResponse, error) {
	return &iamv1.ListPermissionsResponse{Permissions: []*iamv1.Permission{{Service: "iam", PermissionKey: "iam.groups.read"}}}, nil
}

func (f *fakeAccessAdmin) ListAccessRequests(_ context.Context, req *iamv1.ListAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
	f.listedProject = req.ProjectId
	return &iamv1.ListAccessRequestsResponse{AccessRequests: []*iamv1.AccessRequest{{
		AccessRequestId: "ar-1", ProjectId: req.ProjectId, Reason: "incident 42",
		Requester: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "op-1"},
		Status:    iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_PENDING,
	}}}, nil
}

func (f *fakeAccessAdmin) ApproveAccessRequest(_ context.Context, req *iamv1.ApproveAccessRequestRequest) (*iamv1.AccessRequest, error) {
	f.approvedID = req.AccessRequestId
	return &iamv1.AccessRequest{AccessRequestId: req.AccessRequestId, Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_APPROVED}, nil
}

func (f *fakeAccessAdmin) RejectAccessRequest(_ context.Context, req *iamv1.RejectAccessRequestRequest) (*iamv1.AccessRequest, error) {
	f.rejectedID = req.AccessRequestId
	return &iamv1.AccessRequest{AccessRequestId: req.AccessRequestId, Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_REJECTED}, nil
}

func TestPermissionsList_PrintsTheCatalog(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAccessAdmin{}, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "permissions", "list")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "iam.groups.read") {
		t.Errorf("output = %q, want the permission key", stdout.String())
	}
}

func TestAccessRequestsList_ListsRequestsOfTheProject(t *testing.T) {
	// Arrange
	fake := &fakeAccessAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "access-requests", "list", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.listedProject != "proj-1" {
		t.Errorf("ListAccessRequests saw project_id = %q, want proj-1", fake.listedProject)
	}
	for _, want := range []string{"ar-1", "op-1", "incident 42", "pending"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

func TestAccessRequestsApprove_ApprovesWithoutPromptWhenYes(t *testing.T) {
	// Arrange
	fake := &fakeAccessAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "access-requests", "approve", "ar-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.approvedID != "ar-1" {
		t.Errorf("ApproveAccessRequest got %q, want ar-1", fake.approvedID)
	}
}

func TestAccessRequestsReject_RejectsTheRequest(t *testing.T) {
	// Arrange
	fake := &fakeAccessAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "access-requests", "reject", "ar-2", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.rejectedID != "ar-2" {
		t.Errorf("RejectAccessRequest got %q, want ar-2", fake.rejectedID)
	}
}
