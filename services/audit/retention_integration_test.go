package audit

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"connectrpc.com/connect/v2"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// These scenarios run the retention RPCs over the real Postgres policy store
// and, for the change-affects-only-new-events guarantee, over the real ingest
// path into ClickHouse (audit-log-design.md 4.2節). They are registered in
// TestQueryAgainstRealStores so they share its containers.

func updateRetention(t *testing.T, srv *QueryServer, msg *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	t.Helper()
	resp, err := updateCurrent(t, srv, context.Background(), updateRequest(msg))
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func recordOne(t *testing.T, s *stack, project string, n int) {
	t.Helper()
	// A fresh server has an empty policy cache, so it sees the policy as it is now.
	srv, batcher := integrationServer(s.repo, s.policies, RetentionConfig{})
	defer batcher.Close(context.Background())
	if _, err := srv.RecordEvents(connecttest.WithRequest(t, context.Background(), &auditv1.RecordEventsRequest{
		Events: []*auditv1.AuditEvent{liveEvent(ulid(n), project)},
	})); err != nil {
		t.Fatalf("RecordEvents(%d) = %v", n, err)
	}
}

func testRetentionChangeAppliesOnlyToNewEvents(t *testing.T, s *stack) {
	// Arrange: one event is written under 365d, then the policy moves to 30d.
	const project = "it-retention-change"
	srv := newRealQueryServer(s, true)
	if _, err := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_365D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}); err != nil {
		t.Fatalf("UpdateRetentionPolicy(365d): %v", err)
	}
	recordOne(t, s, project, 80)

	// Act
	saved, err := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})
	recordOne(t, s, project, 81)

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy(30d): %v", err)
	}
	if saved.GetRetentionClass() != auditv1.RetentionClass_RETENTION_CLASS_30D || saved.GetUpdateTime() == nil {
		t.Errorf("saved = %v, want 30d with an update time", saved)
	}
	got := map[string]string{}
	for _, e := range listAll(t, s, project) {
		got[e.ID] = e.RetentionClass
	}
	if got[ulid(80)] != "365d" {
		t.Errorf("event written before the change has class %q, want 365d (existing rows must not move)", got[ulid(80)])
	}
	if got[ulid(81)] != "30d" {
		t.Errorf("event written after the change has class %q, want 30d", got[ulid(81)])
	}
	read, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: project}, "user-1")))
	if err != nil || read.GetRetentionClass() != auditv1.RetentionClass_RETENTION_CLASS_30D {
		t.Errorf("GetRetentionPolicy = %v, %v, want the stored 30d policy", read, err)
	}
}

func testRetentionArchiveDisableNeedsConfirmation(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-disable"
	srv := newRealQueryServer(s, true)
	if _, err := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveEnabled: true, ArchiveBucket: testArchiveBucket}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}}); err != nil {
		t.Fatalf("enable archive: %v", err)
	}

	// Act
	_, refused := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})
	stillOn, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: project}, "user-1")))
	confirmed, confirmErr := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, ConfirmArchiveDisable: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	// Assert
	wantCode(t, refused, connect.CodeInvalidArgument)
	if err != nil || !stillOn.GetArchiveEnabled() {
		t.Errorf("after a refused disable: policy = %v, err = %v, want archive still enabled", stillOn, err)
	}
	if confirmErr != nil || confirmed.GetArchiveEnabled() {
		t.Errorf("confirmed disable = %v, err = %v, want archive disabled", confirmed, confirmErr)
	}
}

func testRetentionArchiveBucketLockedWhileEnabled(t *testing.T, s *stack) {
	// Arrange
	const project = "it-archive-bucket-lock"
	srv := newRealQueryServer(s, true)
	enable := &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveEnabled: true, ArchiveBucket: testArchiveBucket}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}}
	if _, err := updateRetention(t, srv, enable); err != nil {
		t.Fatalf("enable archive: %v", err)
	}

	// Act
	_, locked := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveEnabled: true, ArchiveBucket: "other-bucket"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}})
	disabled, disableErr := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, ConfirmArchiveDisable: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})
	switched, switchErr := updateRetention(t, srv, &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveBucket: "other-bucket"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}})

	// Assert
	wantCode(t, locked, connect.CodeFailedPrecondition)
	if disableErr != nil || disabled.GetArchiveEnabled() || disabled.GetArchiveBucket() != testArchiveBucket {
		t.Errorf("disable = %v, err = %v, want archive off with the bucket kept", disabled, disableErr)
	}
	if switchErr != nil || switched.GetArchiveBucket() != "other-bucket" {
		t.Errorf("switch while disabled = %v, err = %v, want the new bucket stored", switched, switchErr)
	}
}
