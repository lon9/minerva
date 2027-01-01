package operators_test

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

	whoAmIResp *iamv1.WhoAmIResponse
	whoAmIErr  error

	grantErr    error
	gotGrantID  string
	revokeErr   error
	gotRevokeID string

	listResp *iamv1.ListOperatorsResponse
	listErr  error
}

func (f *fakeAdmin) WhoAmI(ctx context.Context, req *iamv1.WhoAmIRequest) (*iamv1.WhoAmIResponse, error) {
	return f.whoAmIResp, f.whoAmIErr
}

func (f *fakeAdmin) GrantOperator(ctx context.Context, req *iamv1.GrantOperatorRequest) (*iamv1.GrantOperatorResponse, error) {
	f.gotGrantID = req.GetUserId()
	if f.grantErr != nil {
		return nil, f.grantErr
	}
	return &iamv1.GrantOperatorResponse{}, nil
}

func (f *fakeAdmin) RevokeOperator(ctx context.Context, req *iamv1.RevokeOperatorRequest) (*iamv1.RevokeOperatorResponse, error) {
	f.gotRevokeID = req.GetUserId()
	if f.revokeErr != nil {
		return nil, f.revokeErr
	}
	return &iamv1.RevokeOperatorResponse{}, nil
}

func (f *fakeAdmin) ListOperators(ctx context.Context, req *iamv1.ListOperatorsRequest) (*iamv1.ListOperatorsResponse, error) {
	return f.listResp, f.listErr
}

func TestWhoAmI_PrintsUserIDAndOperatorStatus(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{whoAmIResp: &iamv1.WhoAmIResponse{UserId: "user-1", IsOperator: true}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "whoami")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "user-1") {
		t.Errorf("output = %q, want it to contain the user id", out)
	}
	if !strings.Contains(out, "true") {
		t.Errorf("output = %q, want it to mention is_operator=true", out)
	}
}

func TestGrant_PassesUserID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "grant", "--user", "user-2")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotGrantID != "user-2" {
		t.Errorf("GrantOperator called with user_id %q, want %q", admin.gotGrantID, "user-2")
	}
}

func TestGrant_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{grantErr: status.Error(codes.PermissionDenied, "denied")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "grant", "--user", "user-2")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

// TestRevoke_YesSkipsPromptAndCalls: a non-terminal stdin no longer confirms by
// itself (DES-18, IMP-36), so a script passes --yes.
func TestRevoke_YesSkipsPromptAndCalls(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "revoke", "--user", "user-2", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if admin.gotRevokeID != "user-2" {
		t.Errorf("RevokeOperator called with user_id %q, want %q", admin.gotRevokeID, "user-2")
	}
}

func TestRevoke_RefusesWithoutYesWhenStdinIsNotATerminal(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "revoke", "--user", "user-2")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("Execute error = %v, want a refusal that names --yes", err)
	}
	if admin.gotRevokeID != "" {
		t.Errorf("RevokeOperator was called with %q despite the refusal", admin.gotRevokeID)
	}
}

func TestRevoke_PropagatesFriendlyError(t *testing.T) {
	// Arrange: e.g. the server-side "would leave zero Operators" rejection.
	admin := &fakeAdmin{revokeErr: status.Error(codes.FailedPrecondition, "would leave zero operators")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "revoke", "--user", "user-2", "--yes")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestList_PrintsEachOperatorUserID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{listResp: &iamv1.ListOperatorsResponse{UserIds: []string{"user-1", "user-2"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "operators", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	for _, want := range []string{"user-1", "user-2"} {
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
	err := execCommand(t, f, stdout, "operators", "list")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}
