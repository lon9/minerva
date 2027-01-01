package permcheck_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/permcheck"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeChecker struct {
	allowed bool
	err     error

	gotProjectID     string
	gotPrincipal     *iamv1.Principal
	gotPermissionKey string
}

func (f *fakeChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.gotProjectID = in.GetProjectId()
	f.gotPrincipal = in.GetPrincipal()
	f.gotPermissionKey = in.GetPermissionKey()
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.CheckPermissionResponse{Allowed: f.allowed}, nil
}

func userReq() *struct{} {
	req := &struct{}{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRequireAllowsWhenCheckPermissionAllows(t *testing.T) {
	checker := &fakeChecker{allowed: true}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), checker, "project", "proj-1", "project.read")

	if err != nil {
		t.Fatalf("Require() error = %v, want nil", err)
	}
	if checker.gotProjectID != "proj-1" {
		t.Errorf("gotProjectID = %q, want %q", checker.gotProjectID, "proj-1")
	}
	if checker.gotPermissionKey != "project.read" {
		t.Errorf("gotPermissionKey = %q, want %q", checker.gotPermissionKey, "project.read")
	}
	if checker.gotPrincipal.GetPrincipalId() != "user-1" {
		t.Errorf("gotPrincipal.PrincipalId = %q, want %q", checker.gotPrincipal.GetPrincipalId(), "user-1")
	}
	if checker.gotPrincipal.GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_USER {
		t.Errorf("gotPrincipal.PrincipalType = %v, want USER", checker.gotPrincipal.GetPrincipalType())
	}
}

func TestRequireDeniesWhenCheckPermissionDisallows(t *testing.T) {
	checker := &fakeChecker{allowed: false}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), checker, "project", "proj-1", "project.read")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("Require() error = %v, want a CodePermissionDenied connect.Error", err)
	}
}

func TestRequireCallsCheckPermissionEvenWithAnEmptyProjectID(t *testing.T) {
	// Require has no opinion on this; services/audit validates upfront itself,
	// services/{project,iam/admin} deliberately don't (see Require's doc comment).
	checker := &fakeChecker{allowed: false}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), checker, "project", "", "project.read")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("Require() error = %v, want a CodePermissionDenied connect.Error", err)
	}
	if checker.gotPermissionKey != "project.read" {
		t.Errorf("CheckPermission was not called with an empty project_id")
	}
}

func TestRequireFailsClosedAndDoesNotLeakTheUnderlyingErrorWhenCheckPermissionErrors(t *testing.T) {
	checker := &fakeChecker{err: errors.New("iam authz unreachable: dial tcp 10.0.0.9:9000: connection refused")}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), checker, "project", "proj-1", "project.read")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("Require() error = %v, want a CodePermissionDenied connect.Error (fail closed)", err)
	}
	if !errors.Is(err, permcheck.ErrCheckFailed) {
		t.Errorf("errors.Is(err, ErrCheckFailed) = false, want true (callers distinguish an outage from a real denial)")
	}
	if got := err.Error(); strings.Contains(got, "iam authz unreachable") || strings.Contains(got, "connection refused") {
		t.Errorf("Require() error = %q leaks the underlying CheckPermission error, want it withheld from the caller", got)
	}
}

func TestRequireReturnsCanceledWithoutErrorLogWhenTheRequestContextIsCanceled(t *testing.T) {
	// A client that aborts mid-request (navigating away, a superseded refetch)
	// is not an authz outage: it must not page as ERROR nor read as a denial.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	checker := &fakeChecker{err: context.Canceled}
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	err := permcheck.Require(connecttest.ContextFor(t, ctx, userReq()), logger, checker, "application", "proj-1", "application.gitcredentials.read")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeCanceled {
		t.Fatalf("Require() error = %v, want a CodeCanceled connect.Error", err)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("logged %q, want no ERROR line for a client-side cancellation", logs.String())
	}
}

func TestRequireReturnsDeadlineExceededWhenTheRequestDeadlinePassed(t *testing.T) {
	// Agents read "cancelled" as a person refusing, so a deadline that passes
	// during the permission check must say what it is.
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	checker := &fakeChecker{err: context.Canceled}
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	err := permcheck.Require(connecttest.ContextFor(t, ctx, userReq()), logger, checker, "application", "proj-1", "application.gitcredentials.read")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeDeadlineExceeded {
		t.Fatalf("Require() error = %v, want a CodeDeadlineExceeded connect.Error", err)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("logged %q, want no ERROR line for a passed deadline", logs.String())
	}
}

func TestRequireRejectsAnUnrecognizedOrMissingPrincipalHeader(t *testing.T) {
	checker := &fakeChecker{allowed: true}
	req := &struct{}{}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), req), discardLogger(), checker, "project", "proj-1", "project.read")

	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("Require() error = %v, want a CodeUnauthenticated connect.Error", err)
	}
}

func TestRequireSetsPrincipalTypeServiceAccount(t *testing.T) {
	checker := &fakeChecker{allowed: true}
	req := &struct{}{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "svc-1")

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), req), discardLogger(), checker, "project", "proj-1", "project.read")

	if err != nil {
		t.Fatalf("Require() error = %v, want nil", err)
	}
	if checker.gotPrincipal.GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT {
		t.Errorf("gotPrincipal.PrincipalType = %v, want SERVICE_ACCOUNT", checker.gotPrincipal.GetPrincipalType())
	}
}
