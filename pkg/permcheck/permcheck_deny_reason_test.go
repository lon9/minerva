package permcheck_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/permcheck"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// reasonChecker answers every CheckPermission with a fixed response.
type reasonChecker struct {
	resp *iamv1.CheckPermissionResponse
}

func (c reasonChecker) CheckPermission(context.Context, *iamv1.CheckPermissionRequest, ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return c.resp, nil
}

// ADR-0100: a denial because the OPT_IN service is not enabled is something
// the caller can fix by enabling it, so it must not look like a plain
// permission denial.

func TestRequire_mapsServiceNotEnabledToFailedPreconditionNamingTheService(t *testing.T) {
	// Arrange
	checker := reasonChecker{&iamv1.CheckPermissionResponse{Allowed: false, DenyReason: iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED, ServiceId: "storage"}}

	// Act
	err := permcheck.Require(connecttest.ContextFor(t, context.Background(), userReq()), discardLogger(), checker, "storage", "project-1", "storage.buckets.create")

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want connect.CodeFailedPrecondition", err)
	}
	if !strings.Contains(err.Error(), "storage") || !strings.Contains(err.Error(), "EnableService") {
		t.Errorf("message %q should name the service and the way to enable it", err.Error())
	}
	if errors.Is(err, permcheck.ErrCheckFailed) {
		t.Error("a service-not-enabled denial must not be reported as a failed permission check")
	}
}

func TestRequire_keepsPermissionDeniedForAPlainDenial(t *testing.T) {
	// Arrange
	checker := reasonChecker{&iamv1.CheckPermissionResponse{Allowed: false, DenyReason: iamv1.DenyReason_DENY_REASON_PERMISSION_DENIED}}

	// Act
	err := permcheck.Require(connecttest.ContextFor(t, context.Background(), userReq()), discardLogger(), checker, "storage", "project-1", "storage.buckets.create")

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want connect.CodePermissionDenied", err)
	}
}

func TestRequire_aDenialWithoutAReasonIsAPlainPermissionDenied(t *testing.T) {
	// Arrange: an IAM that does not name a reason must stay fail-closed.
	checker := reasonChecker{&iamv1.CheckPermissionResponse{Allowed: false}}

	// Act
	err := permcheck.Require(connecttest.ContextFor(t, context.Background(), userReq()), discardLogger(), checker, "storage", "project-1", "storage.buckets.create")

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want connect.CodePermissionDenied", err)
	}
}

func TestRequire_namesTheServiceTheIAMReturnsNotTheKeyPrefix(t *testing.T) {
	// Arrange: workloadobs registers keys prefixed "workload.", but the name a
	// Project enables is "workloadobs".
	checker := reasonChecker{&iamv1.CheckPermissionResponse{
		Allowed:    false,
		DenyReason: iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED,
		ServiceId:  "workloadobs",
	}}

	// Act
	err := permcheck.Require(connecttest.ContextFor(t, context.Background(), userReq()), discardLogger(), checker, "workloadobs", "project-1", "workloadobs.logs.read")

	// Assert
	if err == nil || !strings.Contains(err.Error(), `service "workloadobs" is not enabled`) {
		t.Fatalf("err = %v, want it to name service workloadobs", err)
	}
}
