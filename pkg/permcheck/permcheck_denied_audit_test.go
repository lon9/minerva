package permcheck_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/permcheck"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const deniedAuditProjectID = "0b9d7c1e-3f55-4a0e-9d41-6c1f2a7e8b10"

type responseChecker struct {
	resp *iamv1.CheckPermissionResponse
}

func (c responseChecker) CheckPermission(context.Context, *iamv1.CheckPermissionRequest, ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return c.resp, nil
}

func TestRequireRecordsADeniedEventWhenTheCallerLacksThePermission(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	checker := &fakeChecker{allowed: false}

	// Act
	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), checker, "pubsub", deniedAuditProjectID, "pubsub.topics.create", permcheck.WithDeniedAudit(rec))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Require() error = %v, want PermissionDenied", err)
	}
	if len(rec.Events) != 1 {
		t.Fatalf("recorded %d events, want 1: %+v", len(rec.Events), rec.Events)
	}
	got := rec.Events[0]
	want := auditlog.Event{
		ProjectID: deniedAuditProjectID,
		ActorType: auditlog.ActorUser,
		ActorID:   "user-1",
		Action:    "pubsub.topics.create",
		Outcome:   auditlog.OutcomeDenied,
	}
	if got.ProjectID != want.ProjectID || got.ActorType != want.ActorType || got.ActorID != want.ActorID ||
		got.Action != want.Action || got.Outcome != want.Outcome {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

// audit-writer rejects an event without resource_type ("missing_field:
// resource_type is required"), which silently dropped every denial on a real
// cluster while the fake recorder accepted them. Pin the fields it requires.
func TestRequireRecordsADeniedEventThatAuditWriterWouldAccept(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}

	// Act
	_ = permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), &fakeChecker{allowed: false}, "pubsub", deniedAuditProjectID, "pubsub.topics.create", permcheck.WithDeniedAudit(rec))

	// Assert
	if len(rec.Events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(rec.Events))
	}
	got := rec.Events[0]
	if got.ResourceType != "project" || got.ResourceID != deniedAuditProjectID {
		t.Errorf("resource = %q/%q, want project/%s", got.ResourceType, got.ResourceID, deniedAuditProjectID)
	}
}

func TestRequireRecordsAServiceAccountDenialAsAServiceAccountActor(t *testing.T) {
	rec := &auditlogtest.Recorder{}
	req := &struct{}{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")

	_ = permcheck.Require(connecttest.ContextFor(t, t.Context(), req), discardLogger(), &fakeChecker{}, "storage", deniedAuditProjectID, "storage.buckets.list", permcheck.WithDeniedAudit(rec))

	if len(rec.Events) != 1 || rec.Events[0].ActorType != auditlog.ActorServiceAccount {
		t.Fatalf("events = %+v, want one service_account event", rec.Events)
	}
}

func TestRequireDoesNotRecordADenialForAnInvalidProjectID(t *testing.T) {
	// A refused caller controls project_id: recording any string would let
	// them write rows under arbitrary scopes.
	rec := &auditlogtest.Recorder{}

	_ = permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), &fakeChecker{}, "pubsub", "not-a-uuid", "pubsub.topics.create", permcheck.WithDeniedAudit(rec))

	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want nothing for a malformed project_id", rec.Events)
	}
}

func TestRequireDoesNotRecordWhenAllowed(t *testing.T) {
	rec := &auditlogtest.Recorder{}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), &fakeChecker{allowed: true}, "pubsub", deniedAuditProjectID, "pubsub.topics.create", permcheck.WithDeniedAudit(rec))

	if err != nil || len(rec.Events) != 0 {
		t.Errorf("err = %v, events = %+v, want nil and none", err, rec.Events)
	}
}

func TestRequireDoesNotRecordAnOutageAsADenial(t *testing.T) {
	rec := &auditlogtest.Recorder{}

	_ = permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), &fakeChecker{err: context.DeadlineExceeded}, "pubsub", deniedAuditProjectID, "pubsub.topics.create", permcheck.WithDeniedAudit(rec))

	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want nothing when the check itself failed", rec.Events)
	}
}

func TestRequireDoesNotRecordAServiceThatIsNotEnabled(t *testing.T) {
	rec := &auditlogtest.Recorder{}
	checker := responseChecker{resp: &iamv1.CheckPermissionResponse{DenyReason: iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED}}

	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), checker, "pubsub", deniedAuditProjectID, "pubsub.topics.create", permcheck.WithDeniedAudit(rec))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition || len(rec.Events) != 0 {
		t.Errorf("err = %v, events = %+v, want FailedPrecondition and none", err, rec.Events)
	}
}

func TestRequireWithANilRecorderStillDenies(t *testing.T) {
	err := permcheck.Require(connecttest.ContextFor(t, t.Context(), userReq()), discardLogger(), &fakeChecker{}, "pubsub", deniedAuditProjectID, "pubsub.topics.create", permcheck.WithDeniedAudit(nil))

	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("Require() error = %v, want PermissionDenied", err)
	}
}
