package audit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/etag"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// fakePolicyStore is an in-memory double for auditrepo.RetentionPolicyRepository.
// Like the real one, Get returns the defaults for a project with no stored row.
type fakePolicyStore struct {
	stored map[string]auditrepo.RetentionPolicy
	getErr error
	putErr error

	getCalls int
	putCalls int
	lastPut  auditrepo.RetentionPolicy
	now      time.Time
}

func (f *fakePolicyStore) Get(_ context.Context, projectID string) (auditrepo.RetentionPolicy, error) {
	f.getCalls++
	if f.getErr != nil {
		return auditrepo.RetentionPolicy{}, f.getErr
	}
	if p, ok := f.stored[projectID]; ok {
		return p, nil
	}
	return auditrepo.RetentionPolicy{ProjectID: projectID, RetentionClass: auditrepo.DefaultRetentionClass}, nil
}

func (f *fakePolicyStore) Upsert(_ context.Context, p, expected auditrepo.RetentionPolicy) (auditrepo.RetentionPolicy, error) {
	f.putCalls++
	f.lastPut = p
	if f.putErr != nil {
		return auditrepo.RetentionPolicy{}, f.putErr
	}
	if policyETag(f.peek(p.ProjectID)) != policyETag(expected) {
		return auditrepo.RetentionPolicy{}, etag.ErrMismatch
	}
	p.UpdatedAt = f.now
	if f.stored == nil {
		f.stored = map[string]auditrepo.RetentionPolicy{}
	}
	f.stored[p.ProjectID] = p
	return p, nil
}

var policyUpdatedAt = time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)

const testArchiveBucket = "audit-archive"

func storedPolicy(project, class string, archive bool) map[string]auditrepo.RetentionPolicy {
	p := auditrepo.RetentionPolicy{ProjectID: project, RetentionClass: class, ArchiveEnabled: archive, UpdatedAt: policyUpdatedAt}
	if archive {
		p.ArchiveBucket = testArchiveBucket
	}
	return map[string]auditrepo.RetentionPolicy{project: p}
}

// fakeBucketVerifier records the buckets it was asked about.
type fakeBucketVerifier struct {
	err error
	// unversioned makes the bucket report versioning off.
	unversioned bool
	calls       []string
}

func (f *fakeBucketVerifier) VerifyBucket(_ context.Context, projectID, bucket string) (BucketStatus, error) {
	f.calls = append(f.calls, projectID+"/"+bucket)
	return BucketStatus{VersioningEnabled: !f.unversioned}, f.err
}

func newArchiveServerForTest(policies *fakePolicyStore, buckets *fakeBucketVerifier) *QueryServer {
	srv, err := NewQueryServer(QueryDeps{
		Events:   &fakeEventReader{},
		Policies: policies,
		Authz:    &fakeChecker{allowed: true},
		Buckets:  buckets,
	})
	if err != nil {
		panic(err)
	}
	return srv
}

func updateRequest(msg *auditv1.UpdateRetentionPolicyRequest) *auditv1.UpdateRetentionPolicyRequest {
	return withUser(msg, "user-1")
}

func TestGetRetentionPolicyChecksItsReadPermissionOnTheRequestedProject(t *testing.T) {
	// Arrange
	checker := &fakeChecker{allowed: true}
	srv := newRetentionServerForTest(&fakeEventReader{}, &fakePolicyStore{}, checker)
	req := withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: testProject}, "user-1")

	// Act
	_, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetRetentionPolicy: %v", err)
	}
	if checker.calls != 1 {
		t.Fatalf("CheckPermission calls = %d, want 1", checker.calls)
	}
	got := checker.gotReqs[0]
	if got.GetProjectId() != testProject || got.GetPermissionKey() != "audit.retentionpolicies.read" {
		t.Errorf("checked %q on project %q, want audit.retentionpolicies.read on %q", got.GetPermissionKey(), got.GetProjectId(), testProject)
	}
}

func TestGetRetentionPolicyReturnsTheStoredPolicy(t *testing.T) {
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "365d", true)}
	srv := newRetentionServerForTest(&fakeEventReader{}, policies, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: testProject}, "user-1")

	resp, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("GetRetentionPolicy: %v", err)
	}
	got := resp
	if got.GetProjectId() != testProject || got.GetRetentionClass() != auditv1.RetentionClass_RETENTION_CLASS_365D || !got.GetArchiveEnabled() {
		t.Errorf("policy = %v, want 365d with archive enabled on %s", got, testProject)
	}
	if !got.GetUpdateTime().AsTime().Equal(policyUpdatedAt) {
		t.Errorf("updated_at = %v, want %v", got.GetUpdateTime().AsTime(), policyUpdatedAt)
	}
}

func TestGetRetentionPolicyReportsTheDefaultsForAProjectWithoutAPolicy(t *testing.T) {
	srv := newRetentionServerForTest(&fakeEventReader{}, &fakePolicyStore{}, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: testProject}, "user-1")

	resp, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("GetRetentionPolicy: %v", err)
	}
	got := resp
	if got.GetRetentionClass() != auditv1.RetentionClass_RETENTION_CLASS_90D || got.GetArchiveEnabled() {
		t.Errorf("policy = %v, want the 90d default with archive off", got)
	}
	if got.GetUpdateTime() != nil {
		t.Errorf("updated_at = %v, want unset for a policy that was never stored", got.GetUpdateTime())
	}
}

// retentionRPCs runs one guard scenario against both retention RPCs, so the
// authorization rules cannot drift apart between read and write.
var retentionRPCs = map[string]func(testing.TB, *QueryServer, context.Context, string, bool) error{
	"GetRetentionPolicy": func(t testing.TB, s *QueryServer, ctx context.Context, project string, withCaller bool) error {
		req := &auditv1.GetRetentionPolicyRequest{ProjectId: project}
		if withCaller {
			withUser(req, "user-1")
		}
		_, err := s.GetRetentionPolicy(connecttest.WithRequest(t, ctx, req))
		return err
	},
	"UpdateRetentionPolicy": func(t testing.TB, s *QueryServer, ctx context.Context, project string, withCaller bool) error {
		req := &auditv1.UpdateRetentionPolicyRequest{ProjectId: project, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}
		if withCaller {
			withUser(req, "user-1")
		}
		_, err := updateCurrent(t, s, ctx, req)
		return err
	},
}

func TestRetentionRPCsAreGuardedBeforeTouchingTheStore(t *testing.T) {
	tests := []struct {
		name       string
		checker    *fakeChecker
		project    string
		withCaller bool
		want       connect.Code
	}{
		{"permission missing", &fakeChecker{allowed: false}, testProject, true, connect.CodePermissionDenied},
		{"authz check errors (fail closed)", &fakeChecker{err: errors.New("iam authz unreachable")}, testProject, true, connect.CodePermissionDenied},
		{"no caller", &fakeChecker{allowed: true}, testProject, false, connect.CodeUnauthenticated},
		{"no project id", &fakeChecker{allowed: true}, "", true, connect.CodeInvalidArgument},
	}
	for rpc, call := range retentionRPCs {
		for _, tc := range tests {
			t.Run(rpc+"/"+tc.name, func(t *testing.T) {
				policies := &fakePolicyStore{}
				srv := newRetentionServerForTest(&fakeEventReader{}, policies, tc.checker)

				err := call(t, srv, context.Background(), tc.project, tc.withCaller)

				wantCode(t, err, tc.want)
				if policies.getCalls != 0 || policies.putCalls != 0 {
					t.Errorf("the policy store was touched (get=%d put=%d) by a rejected request", policies.getCalls, policies.putCalls)
				}
			})
		}
	}
}

func TestRetentionRPCsAllowTheInternalProjectLikeAnyOtherProject(t *testing.T) {
	// audit-log-design.md 3.4節 (追記 2026-09-22): the internal Project is no
	// longer special-cased here either - a caller holding audit.retentionpolicies.update
	// there goes through the ordinary path, same as any other project.
	for rpc, call := range retentionRPCs {
		t.Run(rpc, func(t *testing.T) {
			policies := &fakePolicyStore{}
			srv := newRetentionServerForTest(&fakeEventReader{}, policies, &fakeChecker{allowed: true})

			err := call(t, srv, context.Background(), testInternalProject, true)

			if err != nil {
				t.Fatalf("%s: %v", rpc, err)
			}
			if policies.getCalls == 0 {
				t.Errorf("the policy store was never read")
			}
		})
	}
}

func TestUpdateRetentionPolicyStoresTheRequestedPolicy(t *testing.T) {
	// Arrange
	policies := &fakePolicyStore{now: policyUpdatedAt}
	checker := &fakeChecker{allowed: true}
	srv, err := NewQueryServer(QueryDeps{Events: &fakeEventReader{}, Policies: policies, Authz: checker, Buckets: &fakeBucketVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D, ArchiveEnabled: true, ArchiveBucket: testArchiveBucket}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}})

	// Act
	resp, err := updateCurrent(t, srv, context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if policies.putCalls != 1 {
		t.Fatalf("Upsert calls = %d, want 1", policies.putCalls)
	}
	want := auditrepo.RetentionPolicy{ProjectID: testProject, RetentionClass: "30d", ArchiveEnabled: true, ArchiveBucket: testArchiveBucket}
	if policies.lastPut != want {
		t.Errorf("stored %+v, want %+v", policies.lastPut, want)
	}
	if got := checker.gotReqs[0].GetPermissionKey(); got != "audit.retentionpolicies.update" {
		t.Errorf("checked %q, want audit.retentionpolicies.update", got)
	}
	if resp.GetRetentionClass() != auditv1.RetentionClass_RETENTION_CLASS_30D || !resp.GetArchiveEnabled() || !resp.GetUpdateTime().AsTime().Equal(policyUpdatedAt) {
		t.Errorf("response = %v, want the stored 30d policy with archive on", resp)
	}
}

func TestUpdateRetentionPolicyDoesNotTouchStoredEvents(t *testing.T) {
	// A class change only applies to events written afterwards (4.2節): the
	// update must not read or rewrite the event store at all.
	events := &fakeEventReader{}
	srv := newRetentionServerForTest(events, &fakePolicyStore{stored: storedPolicy(testProject, "365d", false)}, &fakeChecker{allowed: true})
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	if _, err := updateCurrent(t, srv, context.Background(), req); err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}

	if events.listCalls != 0 || events.getCalls != 0 {
		t.Errorf("event store touched by a policy update (list=%d get=%d)", events.listCalls, events.getCalls)
	}
}

func TestUpdateRetentionPolicyRejectsAnUnusableRetentionClass(t *testing.T) {
	tests := map[string]auditv1.RetentionClass{
		"unspecified": auditv1.RetentionClass_RETENTION_CLASS_UNSPECIFIED,
		"unknown":     auditv1.RetentionClass(99),
	}
	for name, class := range tests {
		t.Run(name, func(t *testing.T) {
			policies := &fakePolicyStore{}
			srv := newRetentionServerForTest(&fakeEventReader{}, policies, &fakeChecker{allowed: true})

			_, err := updateCurrent(t, srv, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: class}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}))

			wantCode(t, err, connect.CodeInvalidArgument)
			if policies.putCalls != 0 {
				t.Errorf("Upsert called %d times for an invalid class", policies.putCalls)
			}
		})
	}
}

func TestUpdateRetentionPolicyValidatesOnlyAfterAuthorizing(t *testing.T) {
	// A caller without permission must not learn how the input is validated.
	srv := newRetentionServerForTest(&fakeEventReader{}, &fakePolicyStore{}, &fakeChecker{allowed: false})

	_, err := updateCurrent(t, srv, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_UNSPECIFIED}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}))

	wantCode(t, err, connect.CodePermissionDenied)
}

func TestUpdateRetentionPolicyArchiveDisableNeedsConfirmation(t *testing.T) {
	// Turning archiving off means un-exported events are deleted when their
	// retention_class expires (4.3節), so only this transition is confirmed.
	tests := []struct {
		name       string
		stored     map[string]auditrepo.RetentionPolicy
		archive    bool
		confirm    string
		wantStored bool
		wantErr    bool
	}{
		{"true to false without confirmation", storedPolicy(testProject, "90d", true), false, "", false, true},
		{"true to false with another project's id", storedPolicy(testProject, "90d", true), false, "proj-other", false, true},
		{"true to false with the project id", storedPolicy(testProject, "90d", true), false, testProject, true, false},
		{"true to true needs no confirmation", storedPolicy(testProject, "90d", true), true, "", true, false},
		{"false to true needs no confirmation", storedPolicy(testProject, "90d", false), true, "", true, false},
		{"false to false needs no confirmation", storedPolicy(testProject, "90d", false), false, "", true, false},
		{"no stored policy is archive-off already", nil, false, "", true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policies := &fakePolicyStore{stored: tc.stored}
			srv := newArchiveServerForTest(policies, &fakeBucketVerifier{})

			_, err := updateCurrent(t, srv, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, ConfirmArchiveDisable: tc.confirm, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveEnabled: tc.archive, ArchiveBucket: testArchiveBucket}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}}))

			if tc.wantErr {
				wantCode(t, err, connect.CodeInvalidArgument)
			} else if err != nil {
				t.Fatalf("UpdateRetentionPolicy: %v", err)
			}
			if stored := policies.putCalls == 1; stored != tc.wantStored {
				t.Errorf("stored = %v, want %v", stored, tc.wantStored)
			}
		})
	}
}

func TestUpdateRetentionPolicyLogsWhoChangedWhat(t *testing.T) {
	// Turning archive off can make un-exported events disappear (4.3節), so a
	// change must leave a trace of who made it and what it replaced.
	// Arrange
	var logs bytes.Buffer
	srv, err := NewQueryServer(QueryDeps{
		Events:   &fakeEventReader{},
		Policies: &fakePolicyStore{stored: storedPolicy(testProject, "90d", true)},
		Authz:    &fakeChecker{allowed: true},
		Logger:   slog.New(slog.NewJSONHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}

	// Act
	_, err = updateCurrent(t, srv, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, ConfirmArchiveDisable: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}))

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	for _, want := range []string{
		`"project_id":"proj-1"`, `"actor_id":"user-1"`,
		`"old_retention_class":"90d"`, `"new_retention_class":"30d"`,
		`"old_archive_enabled":true`, `"new_archive_enabled":false`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %s: %s", want, logs.String())
		}
	}
}

func TestRetentionRPCsHideStoreErrorDetails(t *testing.T) {
	secret := errors.New("postgres: dial tcp 10.0.0.9:5432: connection refused")
	tests := map[string]struct {
		policies *fakePolicyStore
		call     func(*QueryServer) error
	}{
		"get": {&fakePolicyStore{getErr: secret}, func(s *QueryServer) error {
			_, err := s.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: testProject}, "user-1")))
			return err
		}},
		"update, reading the current policy": {&fakePolicyStore{getErr: secret}, func(s *QueryServer) error {
			_, err := updateCurrent(t, s, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}))
			return err
		}},
		"update, writing": {&fakePolicyStore{putErr: secret}, func(s *QueryServer) error {
			_, err := updateCurrent(t, s, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}}))
			return err
		}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			srv := newRetentionServerForTest(&fakeEventReader{}, tc.policies, &fakeChecker{allowed: true})

			err := tc.call(srv)

			wantCode(t, err, connect.CodeInternal)
			if strings.Contains(err.Error(), "10.0.0.9") {
				t.Errorf("internal address leaked to the caller: %v", err)
			}
		})
	}
}

func archiveUpdate(archive bool, bucket string) *auditv1.UpdateRetentionPolicyRequest {
	return updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveEnabled: archive, ArchiveBucket: bucket}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}})
}

func TestUpdateRetentionPolicyEnablingArchiveStoresTheVerifiedBucket(t *testing.T) {
	// Arrange
	policies := &fakePolicyStore{now: policyUpdatedAt}
	buckets := &fakeBucketVerifier{}
	srv := newArchiveServerForTest(policies, buckets)

	// Act
	resp, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if len(buckets.calls) != 1 || buckets.calls[0] != testProject+"/"+testArchiveBucket {
		t.Errorf("verified %v, want [%s/%s]", buckets.calls, testProject, testArchiveBucket)
	}
	if policies.lastPut.ArchiveBucket != testArchiveBucket || resp.GetArchiveBucket() != testArchiveBucket {
		t.Errorf("stored bucket %q, response bucket %q, want %q", policies.lastPut.ArchiveBucket, resp.GetArchiveBucket(), testArchiveBucket)
	}
}

func TestUpdateRetentionPolicyEnablingArchiveWithoutABucketIsRejected(t *testing.T) {
	policies := &fakePolicyStore{}
	buckets := &fakeBucketVerifier{}
	srv := newArchiveServerForTest(policies, buckets)

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, ""))

	wantCode(t, err, connect.CodeInvalidArgument)
	if policies.putCalls != 0 || len(buckets.calls) != 0 {
		t.Errorf("put %d, verified %v; want neither", policies.putCalls, buckets.calls)
	}
}

func TestUpdateRetentionPolicyEnablingArchiveFailsPreconditionWhenTheBucketCannotBeVerified(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode connect.Code
		wantText string
	}{
		{"bucket missing", ErrArchiveBucketNotFound, connect.CodeFailedPrecondition, "bucket"},
		{"storage not enabled", ErrStorageNotEnabled, connect.CodeFailedPrecondition, "storage"},
		{"storage unreachable", errors.New("dial tcp: refused"), connect.CodeUnavailable, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policies := &fakePolicyStore{}
			srv := newArchiveServerForTest(policies, &fakeBucketVerifier{err: tc.err})

			_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

			wantCode(t, err, tc.wantCode)
			if tc.wantText != "" && !strings.Contains(strings.ToLower(err.Error()), tc.wantText) {
				t.Errorf("error %q does not mention %q", err, tc.wantText)
			}
			if policies.putCalls != 0 {
				t.Error("policy was stored although the bucket could not be verified")
			}
		})
	}
}

func TestUpdateRetentionPolicyDoesNotReverifyWhileArchiveStaysEnabled(t *testing.T) {
	// A Storage outage must not block unrelated edits (e.g. the retention class).
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", true)}
	buckets := &fakeBucketVerifier{err: errors.New("storage down")}
	srv := newArchiveServerForTest(policies, buckets)

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if len(buckets.calls) != 0 {
		t.Errorf("verified %v, want no Storage call", buckets.calls)
	}
}

func TestUpdateRetentionPolicyOmittedBucketKeepsTheStoredOne(t *testing.T) {
	// Disabling must not require restating the bucket, which is locked while enabled.
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", true)}
	srv := newArchiveServerForTest(policies, &fakeBucketVerifier{})
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, ConfirmArchiveDisable: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled"}}})

	resp, err := updateCurrent(t, srv, context.Background(), req)

	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if policies.lastPut.ArchiveBucket != testArchiveBucket || resp.GetArchiveEnabled() {
		t.Errorf("stored bucket %q archive=%v, want %q kept and archive off", policies.lastPut.ArchiveBucket, resp.GetArchiveEnabled(), testArchiveBucket)
	}
}

func TestUpdateRetentionPolicyBucketCannotChangeWhileArchiveIsEnabled(t *testing.T) {
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", true)}
	srv := newArchiveServerForTest(policies, &fakeBucketVerifier{})

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, "other-bucket"))

	wantCode(t, err, connect.CodeFailedPrecondition)
	if policies.putCalls != 0 {
		t.Error("bucket changed while archive was enabled")
	}
}

func TestUpdateRetentionPolicyBucketMayChangeWhileArchiveIsDisabled(t *testing.T) {
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", false)}
	buckets := &fakeBucketVerifier{}
	srv := newArchiveServerForTest(policies, buckets)

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(false, "other-bucket"))

	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if policies.lastPut.ArchiveBucket != "other-bucket" || len(buckets.calls) != 0 {
		t.Errorf("stored %q, verified %v; want the new bucket stored without a Storage call", policies.lastPut.ArchiveBucket, buckets.calls)
	}
}

func TestUpdateRetentionPolicyMapsALostBucketLockRaceToFailedPrecondition(t *testing.T) {
	// The read-then-write above is not atomic; the repository's guard is the backstop.
	policies := &fakePolicyStore{putErr: auditrepo.ErrArchiveBucketLocked}
	srv := newArchiveServerForTest(policies, &fakeBucketVerifier{})

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	wantCode(t, err, connect.CodeFailedPrecondition)
}

func TestUpdateRetentionPolicyWithoutAVerifierCannotEnableArchive(t *testing.T) {
	srv := newRetentionServerForTest(&fakeEventReader{}, &fakePolicyStore{}, &fakeChecker{allowed: true})

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	wantCode(t, err, connect.CodeFailedPrecondition)
}

func TestGetRetentionPolicyReturnsTheArchiveBucket(t *testing.T) {
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", true)}
	srv := newRetentionServerForTest(&fakeEventReader{}, policies, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: testProject}, "user-1")

	resp, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("GetRetentionPolicy: %v", err)
	}
	if resp.GetArchiveBucket() != testArchiveBucket {
		t.Errorf("archive_bucket = %q, want %q", resp.GetArchiveBucket(), testArchiveBucket)
	}
}

func TestUpdateRetentionPolicyDisablingKeepsTheStoredBucketEvenIfAnotherIsSent(t *testing.T) {
	policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", true)}
	srv := newArchiveServerForTest(policies, &fakeBucketVerifier{})
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, ConfirmArchiveDisable: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D, ArchiveBucket: "other-bucket"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class", "archive_enabled", "archive_bucket"}}})

	resp, err := updateCurrent(t, srv, context.Background(), req)

	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if policies.lastPut.ArchiveBucket != testArchiveBucket || resp.GetArchiveEnabled() {
		t.Errorf("stored bucket %q archive=%v, want %q kept and archive off", policies.lastPut.ArchiveBucket, resp.GetArchiveEnabled(), testArchiveBucket)
	}
}

func TestUpdateRetentionPolicyMapsAMissingBucketFromTheStoreToInvalidArgument(t *testing.T) {
	policies := &fakePolicyStore{putErr: auditrepo.ErrArchiveBucketRequired}
	srv := newArchiveServerForTest(policies, &fakeBucketVerifier{})

	_, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	wantCode(t, err, connect.CodeInvalidArgument)
}

func TestUpdateRetentionPolicyEnablingArchiveOnAnUnversionedBucketWarnsButSaves(t *testing.T) {
	// Arrange
	policies := &fakePolicyStore{now: policyUpdatedAt}
	srv := newArchiveServerForTest(policies, &fakeBucketVerifier{unversioned: true})

	// Act
	resp, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if !policies.lastPut.ArchiveEnabled {
		t.Error("archive was not enabled; the warning must not block")
	}
	if len(resp.GetWarnings()) != 1 || !strings.Contains(resp.GetWarnings()[0], "versioning") {
		t.Errorf("warnings = %v, want one mentioning versioning", resp.GetWarnings())
	}
}

func TestUpdateRetentionPolicyEnablingArchiveOnAVersionedBucketHasNoWarnings(t *testing.T) {
	// Arrange
	srv := newArchiveServerForTest(&fakePolicyStore{now: policyUpdatedAt}, &fakeBucketVerifier{})

	// Act
	resp, err := updateCurrent(t, srv, context.Background(), archiveUpdate(true, testArchiveBucket))

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if len(resp.GetWarnings()) != 0 {
		t.Errorf("warnings = %v, want none", resp.GetWarnings())
	}
}

func TestUpdateRetentionPolicyKeepsTheStoredValuesTheMaskDoesNotName(t *testing.T) {
	// Arrange: stored 90d with archive on to testArchiveBucket
	policies := &fakePolicyStore{stored: storedPolicy(auditedProject, "90d", true), now: policyUpdatedAt}
	srv := newAuditedServerForTest(t, policies, &fakeChecker{allowed: true}, nil)
	req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{
		ProjectId:  auditedProject,
		Resource:   &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class"}},
	})

	// Act
	_, err := updateCurrent(t, srv, context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if got := policies.lastPut; got.RetentionClass != "30d" || !got.ArchiveEnabled || got.ArchiveBucket != testArchiveBucket {
		t.Errorf("stored = %+v, want 30d with archive still on to %q", got, testArchiveBucket)
	}
}

func TestUpdateRetentionPolicyRejectsAMaskThatIsEmptyOrNamesAnotherField(t *testing.T) {
	for name, mask := range map[string]*fieldmaskpb.FieldMask{
		"empty":         {},
		"unknown field": {Paths: []string{"warnings"}},
		"other field":   {Paths: []string{"project_id"}},
	} {
		t.Run(name, func(t *testing.T) {
			policies := &fakePolicyStore{stored: storedPolicy(auditedProject, "90d", false), now: policyUpdatedAt}
			srv := newAuditedServerForTest(t, policies, &fakeChecker{allowed: true}, nil)
			req := updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: auditedProject, Resource: &auditv1.RetentionPolicy{}, UpdateMask: mask})

			_, err := updateCurrent(t, srv, context.Background(), req)

			wantCode(t, err, connect.CodeInvalidArgument)
			if policies.putCalls != 0 {
				t.Errorf("policy was written %d times for a refused mask", policies.putCalls)
			}
		})
	}
}

// peek reads the stored policy without counting as a Get by the server.
func (f *fakePolicyStore) peek(projectID string) auditrepo.RetentionPolicy {
	if p, ok := f.stored[projectID]; ok {
		return p
	}
	return auditrepo.RetentionPolicy{ProjectID: projectID, RetentionClass: auditrepo.DefaultRetentionClass}
}

// updateCurrent calls UpdateRetentionPolicy as a caller that has just read the
// policy: a request without an etag gets the current one.
func updateCurrent(t testing.TB, s *QueryServer, ctx context.Context, req *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	if r := req.GetResource(); r != nil && r.Etag == "" {
		if fake, ok := s.deps.Policies.(*fakePolicyStore); ok {
			r.Etag = policyETag(fake.peek(req.GetProjectId()))
		} else if current, err := s.deps.Policies.Get(ctx, req.GetProjectId()); err == nil {
			r.Etag = policyETag(current)
		}
	}
	return s.UpdateRetentionPolicy(connecttest.WithRequest(t, ctx, req))
}

func TestUpdateRetentionPolicyRefusesAMissingOrStaleEtag(t *testing.T) {
	stale := policyETag(auditrepo.RetentionPolicy{RetentionClass: "365d"})
	for name, tc := range map[string]struct {
		tag  string
		want connect.Code
	}{
		"missing": {"", connect.CodeInvalidArgument},
		"stale":   {stale, connect.CodeAborted},
	} {
		t.Run(name, func(t *testing.T) {
			policies := &fakePolicyStore{stored: storedPolicy(testProject, "90d", false)}
			srv := newRetentionServerForTest(&fakeEventReader{}, policies, &fakeChecker{allowed: true})

			_, err := srv.UpdateRetentionPolicy(connecttest.WithRequest(t, context.Background(), updateRequest(&auditv1.UpdateRetentionPolicyRequest{ProjectId: testProject, Resource: &auditv1.RetentionPolicy{RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_30D, Etag: tc.tag}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"retention_class"}}})))

			wantCode(t, err, tc.want)
			if policies.putCalls != 0 {
				t.Errorf("stored despite a refused etag (%d writes)", policies.putCalls)
			}
		})
	}
}

// A policy that was never stored has an etag too, so the first update is not
// unconditional.
func TestGetRetentionPolicyReturnsAnEtagForTheDefault(t *testing.T) {
	srv := newRetentionServerForTest(&fakeEventReader{}, &fakePolicyStore{}, &fakeChecker{allowed: true})

	resp, err := srv.GetRetentionPolicy(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetRetentionPolicyRequest{ProjectId: testProject}, "user-1")))

	if err != nil || resp.GetEtag() == "" {
		t.Fatalf("etag = %q, err = %v, want a non-empty etag", resp.GetEtag(), err)
	}
}
