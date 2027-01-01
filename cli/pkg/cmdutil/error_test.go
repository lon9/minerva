package cmdutil_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func TestFriendlyError_Nil_ReturnsNil(t *testing.T) {
	// Act
	got := cmdutil.FriendlyError(nil, false)

	// Assert
	if got != nil {
		t.Errorf("FriendlyError(nil) = %v, want nil", got)
	}
}

func TestFriendlyError_NonGRPCError_PassesThroughUnchanged(t *testing.T) {
	// Arrange
	orig := errors.New("boom")

	// Act
	got := cmdutil.FriendlyError(orig, false)

	// Assert
	if got != orig {
		t.Errorf("FriendlyError(non-gRPC) = %v, want the original error unchanged", got)
	}
}

func TestFriendlyError_Unauthenticated_MentionsAuthLogin(t *testing.T) {
	// Arrange
	err := status.Error(codes.Unauthenticated, "token expired")

	// Act
	got := cmdutil.FriendlyError(err, false)

	// Assert
	if !strings.Contains(got.Error(), "minerva auth login") {
		t.Errorf("FriendlyError() = %q, want it to mention `minerva auth login`", got.Error())
	}
}

func TestFriendlyError_PermissionDenied_KeepsServerMessageAndMentionsRoleBinding(t *testing.T) {
	// Arrange
	err := status.Error(codes.PermissionDenied, "missing config.create on project p-1")

	// Act
	got := cmdutil.FriendlyError(err, false).Error()

	// Assert
	if !strings.Contains(got, "missing config.create on project p-1") {
		t.Errorf("FriendlyError() = %q, want the server message kept", got)
	}
	if !strings.Contains(got, "RoleBinding") {
		t.Errorf("FriendlyError() = %q, want it to mention RoleBinding", got)
	}
}

func TestFriendlyError_NotFoundAndAlreadyExists_UseTheServerMessage(t *testing.T) {
	for _, tc := range []struct {
		code codes.Code
		msg  string
	}{
		{codes.NotFound, "environment env-1 not found"},
		{codes.AlreadyExists, "application web already exists"},
	} {
		// Act
		got := cmdutil.FriendlyError(status.Error(tc.code, tc.msg), false).Error()

		// Assert
		if got != tc.msg {
			t.Errorf("FriendlyError(%s) = %q, want %q", tc.code, got, tc.msg)
		}
	}
}

func TestFriendlyError_NotFoundWithoutServerMessage_FallsBackToFixedText(t *testing.T) {
	// Act
	got := cmdutil.FriendlyError(status.Error(codes.NotFound, ""), false).Error()

	// Assert
	if got != "the requested resource was not found" {
		t.Errorf("FriendlyError() = %q, want the fixed fallback", got)
	}
}

func TestFriendlyError_NotVerbose_OmitsRawGRPCStatus(t *testing.T) {
	// Arrange
	err := status.Error(codes.Unauthenticated, "raw internal detail")

	// Act
	got := cmdutil.FriendlyError(err, false)

	// Assert
	if strings.Contains(got.Error(), "raw internal detail") {
		t.Errorf("FriendlyError(verbose=false) = %q, want the raw status message omitted", got.Error())
	}
}

func TestFriendlyError_Verbose_IncludesRawGRPCStatus(t *testing.T) {
	// Arrange
	err := status.Error(codes.Unauthenticated, "raw internal detail")

	// Act
	got := cmdutil.FriendlyError(err, true)

	// Assert
	if !strings.Contains(got.Error(), "raw internal detail") {
		t.Errorf("FriendlyError(verbose=true) = %q, want the raw status message included", got.Error())
	}
}

func TestFriendlyError_UnmappedCode_DropsTheRPCFrameAndKeepsCodeAndMessage(t *testing.T) {
	// Arrange
	err := status.Error(codes.Internal, "server exploded")

	// Act
	got := cmdutil.FriendlyError(err, false).Error()

	// Assert
	if got != "internal: server exploded" {
		t.Errorf("FriendlyError(codes.Internal) = %q, want %q", got, "internal: server exploded")
	}
}

// TestFriendlyErrorWithMessages_OverrideReplacesDefaultMessage pins
// minerva-operator's escape hatch (docs/design/operator-cli-sdk-design.md 3 章):
// it needs PermissionDenied to say "Operator権限が必要" instead of the
// tenant CLI's RoleBinding wording, since Operator-gated RPCs have no
// RoleBinding concept at all.
func TestFriendlyErrorWithMessages_OverrideReplacesDefaultMessage(t *testing.T) {
	// Arrange
	err := status.Error(codes.PermissionDenied, "denied")

	// Act
	got := cmdutil.FriendlyErrorWithMessages(err, false, map[codes.Code]string{
		codes.PermissionDenied: "operator access required; run `minerva-operator operators whoami`",
	})

	// Assert
	if strings.Contains(got.Error(), "RoleBinding") {
		t.Errorf("FriendlyErrorWithMessages() = %q, want the default RoleBinding wording replaced", got.Error())
	}
	if !strings.Contains(got.Error(), "operator access required") {
		t.Errorf("FriendlyErrorWithMessages() = %q, want it to contain the override message", got.Error())
	}
}

// TestFriendlyErrorWithMessages_UnoverriddenCodeStillUsesDefault confirms
// the override table is merged onto the base table, not a full replacement:
// a code the caller didn't override keeps behaving exactly like
// FriendlyError.
func TestFriendlyErrorWithMessages_UnoverriddenCodeStillUsesDefault(t *testing.T) {
	// Arrange
	err := status.Error(codes.Unauthenticated, "token expired")

	// Act
	got := cmdutil.FriendlyErrorWithMessages(err, false, map[codes.Code]string{
		codes.PermissionDenied: "operator access required",
	})

	// Assert
	if !strings.Contains(got.Error(), "minerva auth login") {
		t.Errorf("FriendlyErrorWithMessages() = %q, want it to mention `minerva auth login` (default, unoverridden)", got.Error())
	}
}

// TestFriendlyError_IsFriendlyErrorWithMessagesAndNilOverrides pins
// FriendlyError as exactly FriendlyErrorWithMessages(err, verbose, nil) -
// not a separately maintained implementation that could drift from it.
func TestFriendlyError_IsFriendlyErrorWithMessagesAndNilOverrides(t *testing.T) {
	// Arrange
	err := status.Error(codes.PermissionDenied, "denied")

	// Act
	got := cmdutil.FriendlyError(err, false)
	want := cmdutil.FriendlyErrorWithMessages(err, false, nil)

	// Assert
	if got.Error() != want.Error() {
		t.Errorf("FriendlyError() = %q, want %q (FriendlyErrorWithMessages(nil))", got.Error(), want.Error())
	}
}

func statusWithReason(t *testing.T, code codes.Code, msg, reason string) error {
	t.Helper()
	st, err := status.New(code, msg).WithDetails(&errdetails.ErrorInfo{Reason: reason, Domain: "minerva"})
	if err != nil {
		t.Fatalf("WithDetails: %v", err)
	}
	return st.Err()
}

func TestFriendlyError_ServerReason_IsShownWithoutVerbose(t *testing.T) {
	// Arrange
	err := statusWithReason(t, codes.ResourceExhausted, "pubsub: quota exceeded: the project already has 20 of 20 topics", "QUOTA_EXCEEDED")

	// Act
	got := cmdutil.FriendlyError(err, false)

	// Assert
	want := "resourceexhausted: pubsub: quota exceeded: the project already has 20 of 20 topics (reason: QUOTA_EXCEEDED)"
	if got.Error() != want {
		t.Errorf("FriendlyError() = %q, want %q", got.Error(), want)
	}
}

func TestFriendlyError_ServerReasonOnKnownCode_IsAppended(t *testing.T) {
	// Arrange
	err := statusWithReason(t, codes.NotFound, "application a1 not found", "STATE_CONFLICT")

	// Act
	got := cmdutil.FriendlyError(err, false)

	// Assert
	if !strings.HasSuffix(got.Error(), "(reason: STATE_CONFLICT)") {
		t.Errorf("FriendlyError() = %q, want the reason appended", got.Error())
	}
}

func TestFriendlyError_ForeignErrorInfoDomain_IsIgnored(t *testing.T) {
	// Arrange
	st, _ := status.New(codes.Aborted, "x").WithDetails(&errdetails.ErrorInfo{Reason: "OTHER", Domain: "other"})

	// Act
	got := cmdutil.FriendlyError(st.Err(), false)

	// Assert
	if strings.Contains(got.Error(), "reason:") {
		t.Errorf("FriendlyError() = %q, want no reason from a foreign domain", got.Error())
	}
}

// Traefik answers 500 with no body when it cannot reach iam-authz, and grpc-go reports it so.
const bareGateway500 = "unexpected HTTP status code received from server: 500 (Internal Server Error); " +
	"malformed header: missing HTTP content-type"

func TestFriendlyError_GatewayBare500_SaysAPlatformServiceMayBeUnavailable(t *testing.T) {
	err := status.Error(codes.Unknown, bareGateway500)

	got := cmdutil.FriendlyError(err, false).Error()
	if !strings.Contains(got, "may be unavailable") || strings.Contains(got, "content-type") {
		t.Errorf("FriendlyError() = %q, want a plain explanation without the transport detail", got)
	}
	if verbose := cmdutil.FriendlyError(err, true).Error(); !strings.Contains(verbose, "content-type") {
		t.Errorf("FriendlyError(verbose) = %q, want the raw status kept", verbose)
	}
}

func TestFriendlyError_AnotherUnknownError_IsNotExplainedAway(t *testing.T) {
	got := cmdutil.FriendlyError(status.Error(codes.Unknown, "boom"), false).Error()
	if got != "unknown: boom" {
		t.Errorf("FriendlyError() = %q, want %q", got, "unknown: boom")
	}
}

// The SDK's default deadline is as long as Traefik's ForwardAuth timeout, so an unreachable
// iam-authz usually ends as the client's own expiry rather than the gateway's 500.
func TestFriendlyError_ClientDeadline_SaysAPlatformServiceMayBeUnavailable(t *testing.T) {
	err := status.Error(codes.DeadlineExceeded, "context deadline exceeded")

	got := cmdutil.FriendlyError(err, false).Error()
	if !strings.Contains(got, "timed out") || !strings.Contains(got, "may be unavailable") {
		t.Errorf("FriendlyError() = %q, want it to say a platform service may be unavailable", got)
	}
	if verbose := cmdutil.FriendlyError(err, true).Error(); !strings.Contains(verbose, "context deadline exceeded") {
		t.Errorf("FriendlyError(verbose) = %q, want the raw status kept", verbose)
	}
}

func TestFriendlyError_ServersOwnDeadlineMessage_IsKept(t *testing.T) {
	err := status.Error(codes.DeadlineExceeded, "the backup did not finish in time")

	got := cmdutil.FriendlyError(err, false).Error()
	if got != "deadlineexceeded: the backup did not finish in time" {
		t.Errorf("FriendlyError() = %q, want the server's words", got)
	}
}

// status.FromError gives a wrapped status the whole wrapped text as its message. A command that
// adds its own context (a --wait that ran out, say) must keep it.
func TestFriendlyError_WrappedDeadline_KeepsTheCallersContext(t *testing.T) {
	err := fmt.Errorf("waiting for build b1: %w", status.Error(codes.DeadlineExceeded, "context deadline exceeded"))

	got := cmdutil.FriendlyError(err, false).Error()
	if !strings.Contains(got, "waiting for build b1") || strings.Contains(got, "may be unavailable") {
		t.Errorf("FriendlyError() = %q, want the caller's context kept", got)
	}
}

func TestFriendlyError_AFailedPermissionCheckDoesNotBlameTheCallersRoles(t *testing.T) {
	err := status.Error(codes.PermissionDenied, "database: check permission database.databases.read: permission check failed")

	got := cmdutil.FriendlyError(err, false).Error()

	if strings.Contains(got, "RoleBinding") || !strings.Contains(got, "try again") {
		t.Errorf("FriendlyError() = %q, want it to say to try again and not to mention a RoleBinding", got)
	}
}
