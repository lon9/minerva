package audit

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// The Audit Log Service's own reads are authorized through the shared guard,
// so a refusal is recorded in the target Project's trail (ADR-0133).
func TestAuditReadsRecordADeniedEventForTheTargetProject(t *testing.T) {
	cases := []struct {
		name       string
		wantAction string
		call       func(srv *QueryServer) error
	}{
		{"ListAuditEvents", PermissionAuditRead, func(srv *QueryServer) error {
			_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.ListAuditEventsRequest{ProjectId: auditedProject}, "user-1")))
			return err
		}},
		{"GetAuditEvent", PermissionAuditRead, func(srv *QueryServer) error {
			_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetAuditEventRequest{ProjectId: auditedProject, AuditEventId: "01ARZ3NDEKTSV4RRFFQ69G5FAV"}, "user-1")))
			return err
		}},
		{"GetArchiveSigningKeys", PermissionAuditRead, func(srv *QueryServer) error {
			_, err := srv.GetArchiveSigningKeys(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetArchiveSigningKeysRequest{ProjectId: auditedProject}, "user-1")))
			return err
		}},
		{"GetRetentionPolicy", PermissionRetentionPolicyRead, func(srv *QueryServer) error {
			_, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: auditedProject}, "user-1")))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &captureRecorder{}
			srv := newAuditedServerForTest(t, &fakePolicyStore{}, &fakeChecker{allowed: false}, rec)

			// Act
			err := tc.call(srv)

			// Assert
			wantCode(t, err, connect.CodePermissionDenied)
			if len(rec.events) != 1 {
				t.Fatalf("recorded %d events, want 1", len(rec.events))
			}
			e := rec.events[0]
			if e.Outcome != auditlog.OutcomeDenied || e.Action != tc.wantAction || e.ProjectID != auditedProject {
				t.Errorf("event = %+v, want denied %s on %s", e, tc.wantAction, auditedProject)
			}
		})
	}
}

// UpdateRetentionPolicy records its own denial (audit.retentionpolicies.update);
// the guard must not add a second event for the same refusal.
func TestUpdateRetentionPolicyDenialIsRecordedOnce(t *testing.T) {
	rec := &captureRecorder{}
	srv := newAuditedServerForTest(t, &fakePolicyStore{}, &fakeChecker{allowed: false}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	_, err := updateCurrent(t, srv, context.Background(), req)

	wantCode(t, err, connect.CodePermissionDenied)
	if len(rec.events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1", len(rec.events))
	}
}
