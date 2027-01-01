package serviceaccounts_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/clitest"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeAdmin struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	createResp *iamv1.CreateInternalServiceAccountResponse
	createErr  error
	gotName    string

	listResp *iamv1.ListInternalServiceAccountsResponse
	listErr  error

	rotateResp  *iamv1.RotateServiceAccountSecretResponse
	rotateErr   error
	gotRotateID string
}

func (f *fakeAdmin) CreateInternalServiceAccount(ctx context.Context, req *iamv1.CreateInternalServiceAccountRequest) (*iamv1.CreateInternalServiceAccountResponse, error) {
	f.gotName = req.GetName()
	return f.createResp, f.createErr
}

func (f *fakeAdmin) ListInternalServiceAccounts(ctx context.Context, req *iamv1.ListInternalServiceAccountsRequest) (*iamv1.ListInternalServiceAccountsResponse, error) {
	return f.listResp, f.listErr
}

func (f *fakeAdmin) RotateServiceAccountSecret(ctx context.Context, req *iamv1.RotateServiceAccountSecretRequest) (*iamv1.RotateServiceAccountSecretResponse, error) {
	f.gotRotateID = req.GetServiceAccountId()
	return f.rotateResp, f.rotateErr
}

func TestCreate_PassesNameAndShowsClientSecretOnce(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{createResp: &iamv1.CreateInternalServiceAccountResponse{
		ServiceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa-2", Name: "audit-log-service"},
		ClientSecret:   "s3cr3t-2",
		HydraClientId:  "hydra-client-2",
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "create", "--name", "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotName != "audit-log-service" {
		t.Errorf("CreateInternalServiceAccount called with name %q, want %q", admin.gotName, "audit-log-service")
	}
	out := stdout.String()
	for _, want := range []string{"sa-2", "s3cr3t-2", "hydra-client-2"} {
		if !strings.Contains(out, want) {
			t.Errorf("output = %q, want it to contain %q", out, want)
		}
	}
}

func TestCreate_AlreadyExisted_OmitsSecret(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{createResp: &iamv1.CreateInternalServiceAccountResponse{
		ServiceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa-2", Name: "audit-log-service"},
		AlreadyExisted: true,
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "create", "--name", "audit-log-service")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if strings.Contains(stdout.String(), "client_secret:") {
		t.Errorf("output = %q, want no client_secret line when already_existed", stdout.String())
	}
}

func TestCreate_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{createErr: status.Error(codes.InvalidArgument, "name must not be empty")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "create", "--name", "x")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestList_PrintsEachServiceAccount(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{listResp: &iamv1.ListInternalServiceAccountsResponse{
		ServiceAccounts: []*iamv1.ServiceAccount{
			{ServiceAccountId: "sa-1", Name: "project-service"},
			{ServiceAccountId: "sa-2", Name: "audit-log-service"},
		},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	for _, want := range []string{"sa-1", "project-service", "sa-2", "audit-log-service"} {
		if !strings.Contains(out, want) {
			t.Errorf("output = %q, want it to contain %q", out, want)
		}
	}
}

func TestList_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{listErr: status.Error(codes.PermissionDenied, "denied")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "list")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestRotateSecret_PassesGivenID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{rotateResp: &iamv1.RotateServiceAccountSecretResponse{
		HydraClientId: "hydra-client-1",
		ClientSecret:  "new-secret",
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "rotate-secret", "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRotateID != "sa-1" {
		t.Errorf("RotateServiceAccountSecret called with service_account_id %q, want %q", admin.gotRotateID, "sa-1")
	}
	if !strings.Contains(stdout.String(), "new-secret") {
		t.Errorf("output = %q, want it to contain the new secret", stdout.String())
	}
}

func TestRotateSecret_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{rotateErr: status.Error(codes.NotFound, "not found")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "service-accounts", "rotate-secret", "sa-1")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestRotateSecret_JSONHoldsTheSecretAndStderrDoesNot(t *testing.T) {
	f, _ := newTestFactory(t, &fakeAdmin{rotateResp: &iamv1.RotateServiceAccountSecretResponse{HydraClientId: "client-1", ClientSecret: "rotated"}})

	stdout, stderr, err := clitest.ExecSplit(newTestRootCmd(f), "service-accounts", "rotate-secret", "sa-1", "-o", "json")
	if err != nil {
		t.Fatalf("err = %v", err)
	}

	if doc := clitest.Document(t, stdout); doc["clientSecret"] != "rotated" {
		t.Errorf("document = %v", doc)
	}
	if strings.Contains(stderr, "rotated") || !strings.Contains(stderr, "store it now") {
		t.Errorf("stderr = %q", stderr)
	}
}
