package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// FriendlyError rewrites a gRPC error into a message that tells a user
// unfamiliar with the underlying RPC status what to do next (design doc 7
// 章). A nil error, a non-gRPC error, or a gRPC code this package doesn't
// have a specific message for all pass through unchanged. When verbose is
// true (--verbose), the raw gRPC status is appended so it isn't lost.
// Equivalent to FriendlyErrorWithMessages(err, verbose, nil).
func FriendlyError(err error, verbose bool) error {
	return FriendlyErrorWithMessages(err, verbose, nil)
}

// FriendlyErrorWithMessages is FriendlyError with the per-code message
// table overridable: overrides is merged onto the default table (a code
// present in overrides replaces the default message for that code; every
// other code keeps behaving exactly like FriendlyError). minerva-operator
// uses this for PermissionDenied, whose default RoleBinding-flavored
// wording doesn't apply to Operator-gated RPCs, which have no RoleBinding
// concept at all (docs/design/operator-cli-sdk-design.md 3 章).
func FriendlyErrorWithMessages(err error, verbose bool, overrides map[codes.Code]string) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	if msg, ok := unansweredMessage(st); ok {
		if verbose {
			return fmt.Errorf("%s (%s: %s)", msg, st.Code(), st.Message())
		}
		return errors.New(msg)
	}
	hint, known := overrides[st.Code()]
	if !known {
		hint, known = friendlyMessage(st.Code())
	}
	if !known {
		// Without a table entry, drop gRPC's "rpc error: code = ..." frame
		// but keep the code and the server's own words.
		return fmt.Errorf("%s: %s%s", strings.ToLower(st.Code().String()), st.Message(), reasonSuffix(st))
	}
	msg := composeMessage(st, hint) + reasonSuffix(st)
	if verbose {
		return fmt.Errorf("%s (%s: %s)", msg, st.Code(), st.Message())
	}
	return errors.New(msg)
}

// dependencyHint names the likely cause of a call that no service answered.
const dependencyHint = "a platform service it depends on, such as authorization, may be unavailable; " +
	"try again later"

// unansweredMessage explains a call that ended without a service's answer. An unreachable
// iam-authz shows up either way: the SDK's default deadline and Traefik's ForwardAuth timeout are
// equally long, so whichever fires first decides what the caller sees.
func unansweredMessage(st *status.Status) (string, bool) {
	switch {
	case isBareGatewayError(st):
		return "the API gateway answered HTTP 500 with no body: " + dependencyHint, true
	case isClientDeadline(st):
		return "the request timed out with no answer: " + dependencyHint, true
	default:
		return "", false
	}
}

// isBareGatewayError recognizes a 500 that no service wrote: a service always sends a gRPC
// content-type, while Traefik sends none when its ForwardAuth call fails.
func isBareGatewayError(st *status.Status) bool {
	return st.Code() == codes.Unknown &&
		strings.Contains(st.Message(), "HTTP status code received from server: 500") &&
		strings.Contains(st.Message(), "missing HTTP content-type")
}

// isClientDeadline recognizes a deadline that expired on the caller's side, as opposed to a
// DeadlineExceeded a service answered with its own words.
func isClientDeadline(st *status.Status) bool {
	return st.Code() == codes.DeadlineExceeded && st.Message() == context.DeadlineExceeded.Error()
}

// serverErrorDomain is the ErrorInfo domain the services' reason codes carry
// (pkg/connecterr.Domain; the CLI does not import server packages).
const serverErrorDomain = "minerva"

// reasonSuffix returns " (reason: CODE)" when the server attached a reason
// code to the error, so a caller sees QUOTA_EXCEEDED or DELETION_PROTECTED
// without --verbose. The trace id of an internal error is already in the
// server's message.
func reasonSuffix(st *status.Status) string {
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok && info.GetDomain() == serverErrorDomain && info.GetReason() != "" {
			return " (reason: " + info.GetReason() + ")"
		}
	}
	return ""
}

// checkFailedSuffix ends the server's message when the permission check itself failed (an outage), which
// is refused like a missing permission (pkg/permcheck.ErrCheckFailed; cli/ does not import that package).
const checkFailedSuffix = "permission check failed"

// composeMessage puts the server's message first (design doc 7 章, DES-18):
// NotFound and AlreadyExists use it as is, since it names which resource;
// PermissionDenied keeps it and adds the hint as the next action. The fixed
// hint stands alone when the server sent no message or for Unauthenticated,
// whose server text carries nothing a user can act on.
func composeMessage(st *status.Status, hint string) string {
	server := st.Message()
	if server == "" || st.Code() == codes.Unauthenticated {
		return hint
	}
	if st.Code() == codes.PermissionDenied && strings.HasSuffix(server, checkFailedSuffix) {
		return server + ": the platform could not check your permissions, so it refused; try again shortly"
	}
	if st.Code() == codes.PermissionDenied {
		return server + ": " + hint
	}
	return server
}

func friendlyMessage(code codes.Code) (string, bool) {
	switch code {
	case codes.Unauthenticated:
		return "not authenticated; run `minerva auth login`", true
	case codes.PermissionDenied:
		return "permission denied for this operation (you may be missing a RoleBinding for this project)", true
	case codes.NotFound:
		return "the requested resource was not found", true
	case codes.AlreadyExists:
		return "a resource with that identifier already exists", true
	default:
		return "", false
	}
}
