package audit

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// auditedProject has the shape of a real project ID: a denied caller controls
// the project_id it sends, so only that shape is ever recorded for a refusal.
const auditedProject = "3f2b1c4e-0000-4000-8000-000000000001"

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func newAuditedServerForTest(t *testing.T, policies *fakePolicyStore, checker *fakeChecker, rec auditlog.Recorder) *QueryServer {
	t.Helper()
	srv, err := NewQueryServer(QueryDeps{
		Events:   &fakeEventReader{},
		Policies: policies,
		Authz:    checker,
		Buckets:  &fakeBucketVerifier{},
		Audit:    rec,
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func eventMetadata(t *testing.T, e auditlog.Event) map[string]any {
	t.Helper()
	if e.Metadata == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Metadata), &m); err != nil {
		t.Fatalf("metadata %q is not a JSON object: %v", e.Metadata, err)
	}
	return m
}

func TestUpdateRetentionPolicyRecordsASuccessEventWithTheBeforeAndAfter(t *testing.T) {
	// Arrange
	rec := &captureRecorder{}
	policies := &fakePolicyStore{stored: storedPolicy(auditedProject, "90d", false), now: policyUpdatedAt}
	srv := newAuditedServerForTest(t, policies, &fakeChecker{allowed: true}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_365D, ArchiveEnabled: true, ArchiveBucket: testArchiveBucket}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}})

	// Act
	if _, err := updateCurrent(t, srv, context.Background(), req); err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}

	// Assert
	if len(rec.events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(rec.events))
	}
	e := rec.events[0]
	if e.ProjectID != auditedProject || e.Action != "audit.retentionpolicies.update" ||
		e.ResourceType != "retention_policy" || e.ResourceID != auditedProject ||
		e.Outcome != auditlog.OutcomeSuccess || e.ActorType != auditlog.ActorUser || e.ActorID != "user-1" {
		t.Errorf("event = %+v", e)
	}
	m := eventMetadata(t, e)
	want := map[string]any{
		"old_retention_class": "90d", "new_retention_class": "365d",
		"old_archive_enabled": false, "new_archive_enabled": true,
		"old_archive_bucket": "", "new_archive_bucket": testArchiveBucket,
		"archive_disable_confirmed": false,
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("metadata[%q] = %v, want %v", k, m[k], v)
		}
	}
}

func TestUpdateRetentionPolicyRecordsWhetherTheArchiveDisableWasConfirmed(t *testing.T) {
	rec := &captureRecorder{}
	policies := &fakePolicyStore{stored: storedPolicy(auditedProject, "90d", true), now: policyUpdatedAt}
	srv := newAuditedServerForTest(t, policies, &fakeChecker{allowed: true}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, ConfirmArchiveDisable: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveEnabled: false}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	if _, err := updateCurrent(t, srv, context.Background(), req); err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}

	m := eventMetadata(t, rec.events[0])
	if m["old_archive_enabled"] != true || m["new_archive_enabled"] != false || m["archive_disable_confirmed"] != true {
		t.Errorf("metadata = %v, want archive on->off with the confirmation recorded", m)
	}
}

func TestUpdateRetentionPolicyRecordsAnOperatorAsAnOperator(t *testing.T) {
	rec := &captureRecorder{}
	srv := newAuditedServerForTest(t, &fakePolicyStore{now: policyUpdatedAt}, &fakeChecker{allowed: true}, rec)
	req := withOperator(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}, "op-1")

	if _, err := updateCurrent(t, srv, context.Background(), req); err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}

	if got := rec.events[0].ActorType; got != auditlog.ActorOperator {
		t.Errorf("actor_type = %q, want operator", got)
	}
}

func TestUpdateRetentionPolicyRecordsTheClientTheCallerActedThrough(t *testing.T) {
	rec := &captureRecorder{}
	srv := newAuditedServerForTest(t, &fakePolicyStore{now: policyUpdatedAt}, &fakeChecker{allowed: true}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalClientID, "mcp-client")

	if _, err := updateCurrent(t, srv, context.Background(), req); err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}

	if got := eventMetadata(t, rec.events[0])["client_id"]; got != "mcp-client" {
		t.Errorf("metadata client_id = %v, want mcp-client", got)
	}
}

func TestUpdateRetentionPolicyRecordsADeniedEventWithoutTheRequestedValues(t *testing.T) {
	// Arrange
	rec := &captureRecorder{}
	policies := &fakePolicyStore{}
	srv := newAuditedServerForTest(t, policies, &fakeChecker{allowed: false}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	// Act
	_, err := updateCurrent(t, srv, context.Background(), req)

	// Assert
	wantCode(t, err, connect.CodePermissionDenied)
	if len(rec.events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(rec.events))
	}
	e := rec.events[0]
	if e.Outcome != auditlog.OutcomeDenied || e.Action != "audit.retentionpolicies.update" || e.ProjectID != auditedProject {
		t.Errorf("event = %+v, want a denied update on %s", e, auditedProject)
	}
	if _, ok := eventMetadata(t, e)["new_retention_class"]; ok {
		t.Errorf("a refused caller's requested values were recorded: %s", e.Metadata)
	}
	if policies.putCalls != 0 {
		t.Errorf("a refused update still wrote the policy")
	}
}

func TestUpdateRetentionPolicyRecordsAnErrorWhenThePermissionCheckItselfFails(t *testing.T) {
	// An unreachable IAM Authz fails closed, but the trail must not read an
	// outage as the caller being refused.
	rec := &captureRecorder{}
	srv := newAuditedServerForTest(t, &fakePolicyStore{}, &fakeChecker{err: errors.New("authz down")}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	_, err := updateCurrent(t, srv, context.Background(), req)

	wantCode(t, err, connect.CodePermissionDenied)
	if len(rec.events) != 1 || rec.events[0].Outcome != auditlog.OutcomeError {
		t.Fatalf("events = %+v, want one with outcome error", rec.events)
	}
}

func TestUpdateRetentionPolicyRecordsAnErrorWhenTheStoreFails(t *testing.T) {
	rec := &captureRecorder{}
	srv := newAuditedServerForTest(t, &fakePolicyStore{putErr: errors.New("db down")}, &fakeChecker{allowed: true}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	_, err := updateCurrent(t, srv, context.Background(), req)

	wantCode(t, err, connect.CodeInternal)
	if len(rec.events) != 1 || rec.events[0].Outcome != auditlog.OutcomeError {
		t.Fatalf("events = %+v, want one with outcome error", rec.events)
	}
	if got := eventMetadata(t, rec.events[0])["new_retention_class"]; got != "30d" {
		t.Errorf("metadata new_retention_class = %v, want the requested 30d", got)
	}
}

func TestUpdateRetentionPolicyDoesNotRecordRejectedInput(t *testing.T) {
	// A caller's own mistake (bad class, missing bucket) is not an outcome of
	// the policy: nothing changed and nothing was refused.
	tests := map[string]*auditv1.UpdateRetentionPolicyRequest{
		"bad class": {ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_UNSPECIFIED}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}},
		"archive on without a bucket": {
			ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D, ArchiveEnabled: true}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}},
		},
	}
	for name, msg := range tests {
		t.Run(name, func(t *testing.T) {
			rec := &captureRecorder{}
			srv := newAuditedServerForTest(t, &fakePolicyStore{}, &fakeChecker{allowed: true}, rec)

			_, err := updateCurrent(t, srv, context.Background(), updateRequest(msg))

			wantCode(t, err, connect.CodeInvalidArgument)
			if len(rec.events) != 0 {
				t.Errorf("recorded %+v for rejected input", rec.events)
			}
		})
	}
}

func TestUpdateRetentionPolicyDoesNotRecordARefusalForAnInventedProjectID(t *testing.T) {
	// A refused caller controls project_id: recording any string would let it
	// write events under arbitrary scopes just by being denied.
	rec := &captureRecorder{}
	srv := newAuditedServerForTest(t, &fakePolicyStore{}, &fakeChecker{allowed: false}, rec)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: "not-a-project-id", Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	_, err := updateCurrent(t, srv, context.Background(), req)

	wantCode(t, err, connect.CodePermissionDenied)
	if len(rec.events) != 0 {
		t.Errorf("recorded %+v for an invented project_id", rec.events)
	}
}

func TestUpdateRetentionPolicyWithoutARecorderStillWorks(t *testing.T) {
	srv := newAuditedServerForTest(t, &fakePolicyStore{now: policyUpdatedAt}, &fakeChecker{allowed: true}, nil)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	if _, err := updateCurrent(t, srv, context.Background(), req); err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
}
