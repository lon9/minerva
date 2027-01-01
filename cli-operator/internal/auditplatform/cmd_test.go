package auditplatform_test

import (
	"context"
	"strings"
	"testing"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

type fakeAdmin struct {
	auditv1.UnimplementedAuditPlatformAdminServiceServer

	events  []*auditv1.AuditEvent
	gotList *auditv1.ListPlatformAuditEventsRequest
	gotGet  *auditv1.GetPlatformAuditEventRequest
}

func (f *fakeAdmin) ListPlatformAuditEvents(_ context.Context, r *auditv1.ListPlatformAuditEventsRequest) (*auditv1.ListPlatformAuditEventsResponse, error) {
	f.gotList = r
	return &auditv1.ListPlatformAuditEventsResponse{Events: f.events}, nil
}

func (f *fakeAdmin) GetPlatformAuditEvent(_ context.Context, r *auditv1.GetPlatformAuditEventRequest) (*auditv1.AuditEvent, error) {
	f.gotGet = r
	return f.events[0], nil
}

func TestList_PrintsEventsAndPassesFilters(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{events: []*auditv1.AuditEvent{
		{AuditEventId: "evt-1", Action: "operator.grant", ActorType: auditv1.ActorType_ACTOR_TYPE_OPERATOR, Outcome: auditv1.Outcome_OUTCOME_SUCCESS},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "audit", "list", "--action", "operator.grant", "--actor-type", "operator", "--outcome", "success")

	// Assert
	if err != nil {
		t.Fatalf("audit list: %v", err)
	}
	if admin.gotList.GetAction() != "operator.grant" ||
		admin.gotList.GetActorType() != auditv1.ActorType_ACTOR_TYPE_OPERATOR ||
		admin.gotList.GetOutcome() != auditv1.Outcome_OUTCOME_SUCCESS {
		t.Errorf("filters not passed: %v", admin.gotList)
	}
	if out := stdout.String(); !strings.Contains(out, "evt-1") || !strings.Contains(out, "operator.grant") {
		t.Errorf("output lacks the event: %q", out)
	}
}

func TestList_RejectsAnUnknownOutcomeBeforeCallingTheServer(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "audit", "list", "--outcome", "bogus")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--outcome") {
		t.Fatalf("want an --outcome error, got %v", err)
	}
	if admin.gotList != nil {
		t.Error("the server was called despite the invalid flag")
	}
}

func TestGet_PrintsTheEventByID(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{events: []*auditv1.AuditEvent{{AuditEventId: "evt-9", Action: "operator.revoke"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "audit", "get", "evt-9")

	// Assert
	if err != nil {
		t.Fatalf("audit get: %v", err)
	}
	if admin.gotGet.GetAuditEventId() != "evt-9" {
		t.Errorf("event id = %q, want evt-9", admin.gotGet.GetAuditEventId())
	}
	if !strings.Contains(stdout.String(), "operator.revoke") {
		t.Errorf("output lacks the event: %q", stdout.String())
	}
}
