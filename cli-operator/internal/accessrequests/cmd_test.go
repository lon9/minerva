package accessrequests_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/accessrequests"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeRequests struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	gotCreate   *iamv1.CreateAccessRequestRequest
	gotWithdraw *iamv1.WithdrawAccessRequestRequest
	listed      []*iamv1.AccessRequest
}

func (f *fakeRequests) CreateAccessRequest(_ context.Context, req *iamv1.CreateAccessRequestRequest) (*iamv1.AccessRequest, error) {
	f.gotCreate = req
	return &iamv1.AccessRequest{AccessRequestId: "ar-1", Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_PENDING}, nil
}

func (f *fakeRequests) WithdrawAccessRequest(_ context.Context, req *iamv1.WithdrawAccessRequestRequest) (*iamv1.AccessRequest, error) {
	f.gotWithdraw = req
	return &iamv1.AccessRequest{AccessRequestId: req.GetAccessRequestId()}, nil
}

func (f *fakeRequests) ListAccessRequests(_ context.Context, _ *iamv1.ListPlatformAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
	return &iamv1.ListAccessRequestsResponse{AccessRequests: f.listed}, nil
}

func execCommand(t *testing.T, admin *fakeRequests, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	f, out := optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, admin)
	})
	*stdout = *out
	return clitest.Exec(t, optest.NewRootCmd(accessrequests.NewCommand(f)), stdout, args...)
}

func TestCreate_SendsProjectRoleAndReason(t *testing.T) {
	// Arrange
	admin := &fakeRequests{}
	var stdout bytes.Buffer

	// Act
	err := execCommand(t, admin, &stdout, "access-requests", "create", "--project", "proj-1", "--role", "role-1", "--reason", "oncall")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotCreate
	if got.GetProjectId() != "proj-1" || got.GetRequestedRoleId() != "role-1" || got.GetReason() != "oncall" {
		t.Errorf("CreateAccessRequest received %+v", got)
	}
}

func TestWithdraw_SendsIDWhenConfirmed(t *testing.T) {
	// Arrange
	admin := &fakeRequests{}
	var stdout bytes.Buffer

	// Act
	err := execCommand(t, admin, &stdout, "access-requests", "withdraw", "ar-9", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotWithdraw.GetAccessRequestId() != "ar-9" {
		t.Errorf("WithdrawAccessRequest received %q, want ar-9", admin.gotWithdraw.GetAccessRequestId())
	}
}

func TestList_PrintsEveryRequest(t *testing.T) {
	// Arrange
	admin := &fakeRequests{listed: []*iamv1.AccessRequest{
		{AccessRequestId: "ar-1", ProjectId: "proj-1", Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_PENDING},
		{AccessRequestId: "ar-2", ProjectId: "proj-2", Status: iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_PENDING},
	}}
	var stdout bytes.Buffer

	// Act
	err := execCommand(t, admin, &stdout, "access-requests", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "ar-1") || !strings.Contains(stdout.String(), "ar-2") {
		t.Errorf("output %q, want both requests", stdout.String())
	}
}
