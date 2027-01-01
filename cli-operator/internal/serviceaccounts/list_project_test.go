package serviceaccounts_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeProjectServiceAccounts struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	gotProjectID string
}

func (f *fakeProjectServiceAccounts) ListProjectServiceAccounts(_ context.Context, req *iamv1.ListProjectServiceAccountsRequest) (*iamv1.ListProjectServiceAccountsResponse, error) {
	f.gotProjectID = req.GetProjectId()
	return &iamv1.ListProjectServiceAccountsResponse{ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa-tenant", Name: "ci-bot"}}}, nil
}

func TestListProject_PassesProjectIDAndPrintsAccounts(t *testing.T) {
	// Arrange
	admin := &fakeProjectServiceAccounts{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "list-project", "--project-id", "proj-7")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotProjectID != "proj-7" {
		t.Errorf("ListProjectServiceAccounts received project_id %q, want proj-7", admin.gotProjectID)
	}
	if !strings.Contains(stdout.String(), "sa-tenant") {
		t.Errorf("output %q, want the tenant ServiceAccount", stdout.String())
	}
}
