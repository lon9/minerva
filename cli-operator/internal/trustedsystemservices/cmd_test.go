package trustedsystemservices_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeAdmin struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	registerErr           error
	gotRegisterServiceAcc string
	gotRegisterGroup      string

	revokeErr           error
	gotRevokeServiceAcc string

	listResp *iamv1.ListTrustedSystemServicesResponse
	listErr  error

	gotRecipient *iamv1.SetOperatorNotificationRecipientRequest
}

func (f *fakeAdmin) SetOperatorNotificationRecipient(ctx context.Context, req *iamv1.SetOperatorNotificationRecipientRequest) (*iamv1.SetOperatorNotificationRecipientResponse, error) {
	f.gotRecipient = req
	return &iamv1.SetOperatorNotificationRecipientResponse{}, nil
}

func (f *fakeAdmin) RegisterTrustedSystemService(ctx context.Context, req *iamv1.RegisterTrustedSystemServiceRequest) (*iamv1.RegisterTrustedSystemServiceResponse, error) {
	f.gotRegisterServiceAcc = req.GetServiceAccountId()
	f.gotRegisterGroup = req.GetServiceGroup()
	if f.registerErr != nil {
		return nil, f.registerErr
	}
	return &iamv1.RegisterTrustedSystemServiceResponse{}, nil
}

func (f *fakeAdmin) RevokeTrustedSystemService(ctx context.Context, req *iamv1.RevokeTrustedSystemServiceRequest) (*iamv1.RevokeTrustedSystemServiceResponse, error) {
	f.gotRevokeServiceAcc = req.GetServiceAccountId()
	if f.revokeErr != nil {
		return nil, f.revokeErr
	}
	return &iamv1.RevokeTrustedSystemServiceResponse{}, nil
}

func (f *fakeAdmin) ListTrustedSystemServices(ctx context.Context, req *iamv1.ListTrustedSystemServicesRequest) (*iamv1.ListTrustedSystemServicesResponse, error) {
	return f.listResp, f.listErr
}

func TestRegister_PassesServiceAccountID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "register", "--service-account", "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRegisterServiceAcc != "sa-1" {
		t.Errorf("RegisterTrustedSystemService called with service_account_id %q, want %q", admin.gotRegisterServiceAcc, "sa-1")
	}
}

func TestRegister_PassesServiceGroup(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "register", "--service-account", "sa-1", "--service-group", "orchestrator")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRegisterGroup != "orchestrator" {
		t.Errorf("RegisterTrustedSystemService called with service_group %q, want %q", admin.gotRegisterGroup, "orchestrator")
	}
}

func TestRegister_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{registerErr: status.Error(codes.PermissionDenied, "denied")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "register", "--service-account", "sa-1")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

// TestRevoke_NonInteractiveSkipsPromptAndCalls mirrors
// cli/pkg/iam/serviceaccounts_test.go's own
// TestServiceAccountsDelete_NonInteractiveDeletesWithoutPrompt precedent:
// the test Factory's stdin is not a *os.File, so f.IsInteractive() is false
// and cmdutil.Confirm auto-skips the prompt (proceeds) even without --yes.
func TestRevoke_YesSkipsPromptAndCalls(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "revoke", "--service-account", "sa-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRevokeServiceAcc != "sa-1" {
		t.Errorf("RevokeTrustedSystemService called with service_account_id %q, want %q", admin.gotRevokeServiceAcc, "sa-1")
	}
	if strings.Contains(stdout.String(), "[y/N]") {
		t.Errorf("output = %q, want no interactive prompt in a non-TTY test run", stdout.String())
	}
}

func TestRevoke_WithYesFlag_Calls(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "revoke", "--service-account", "sa-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRevokeServiceAcc != "sa-1" {
		t.Errorf("RevokeTrustedSystemService called with service_account_id %q, want %q", admin.gotRevokeServiceAcc, "sa-1")
	}
}

func TestList_PrintsEachTrustedService(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{listResp: &iamv1.ListTrustedSystemServicesResponse{
		TrustedSystemServices: []*iamv1.TrustedSystemService{
			{ServiceAccountId: "sa-1", GrantedBy: "user-1"},
		},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	for _, want := range []string{"sa-1", "user-1"} {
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
	err := execCommand(t, f, stdout, "trusted-system-services", "list")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestNotificationRecipient_EnablesDeliveryByDefault(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "notification-recipient", "--service-account", "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRecipient == nil || admin.gotRecipient.GetServiceAccountId() != "sa-1" || !admin.gotRecipient.GetReceives() {
		t.Errorf("request = %+v, want sa-1 / receives=true", admin.gotRecipient)
	}
}

func TestNotificationRecipient_DisableTurnsDeliveryOff(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "notification-recipient", "--service-account", "sa-1", "--disable")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRecipient == nil || admin.gotRecipient.GetReceives() {
		t.Errorf("request = %+v, want receives=false", admin.gotRecipient)
	}
}

func TestList_ShowsWhetherEachServiceReceivesOperatorNotifications(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{listResp: &iamv1.ListTrustedSystemServicesResponse{
		TrustedSystemServices: []*iamv1.TrustedSystemService{
			{ServiceAccountId: "sa-auto", ReceivesOperatorNotifications: true},
		},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "trusted-system-services", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	for _, want := range []string{"OPERATOR_NOTIFICATIONS", "true"} {
		if !strings.Contains(out, want) {
			t.Errorf("output = %q, want it to contain %q", out, want)
		}
	}
}
