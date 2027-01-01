package project_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// fakeDeletionTaskOperator records the operator's retry and skip calls.
type fakeDeletionTaskOperator struct {
	retried, skipped [][2]string
	// skipMeta is the skippedBy and reason of each skipped call, in order.
	skipMeta [][2]string
	err      error
}

func (f *fakeDeletionTaskOperator) RetryFailedTask(_ context.Context, projectID, serviceName string) error {
	f.retried = append(f.retried, [2]string{projectID, serviceName})
	return f.err
}

func (f *fakeDeletionTaskOperator) SkipFailedTask(_ context.Context, projectID, serviceName, skippedBy, reason string) error {
	f.skipped = append(f.skipped, [2]string{projectID, serviceName})
	f.skipMeta = append(f.skipMeta, [2]string{skippedBy, reason})
	return f.err
}

func operatorHeaders() map[string]string {
	return map[string]string{
		forwardauth.HeaderPrincipalType:     "user",
		forwardauth.HeaderPrincipalID:       "operator-1",
		forwardauth.HeaderPrincipalOperator: "true",
	}
}

func withHeaders[T any](req *T, headers map[string]string) *T {
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func newDeletionTaskServer(t *testing.T, ops *fakeDeletionTaskOperator, rec auditlog.Recorder) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithDeletionTaskOperator(ops), project.WithPlatformAuditRecorder(rec))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func TestPlatformServer_RetryProjectDeletionTask_RetriesTheFailedTaskAndAuditsIt(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)
	req := withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build"}, operatorHeaders())

	// Act
	_, err := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("RetryProjectDeletionTask: %v", err)
	}
	if len(ops.retried) != 1 || ops.retried[0] != [2]string{testProjectUUID, "build"} {
		t.Fatalf("retried = %v, want [[%s build]]", ops.retried, testProjectUUID)
	}
	e := requireOneAuditEvent(t, rec)
	if e.Action != "project.projects.deletionTaskRetried" || e.ProjectID != testProjectUUID ||
		e.ActorType != auditlog.ActorOperator || e.ActorID != "operator-1" || e.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("event = %+v", e)
	}
	var md struct {
		ServiceName string `json:"service_name"`
	}
	if err := json.Unmarshal([]byte(e.Metadata), &md); err != nil || md.ServiceName != "build" {
		t.Errorf("metadata = %q (%v), want service_name=build", e.Metadata, err)
	}
}

func TestPlatformServer_SkipProjectDeletionTask_SkipsTheFailedTaskAndAuditsTheReason(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)
	req := withHeaders(&projectv1.SkipProjectDeletionTaskRequest{
		ProjectId: testProjectUUID, ServiceName: "storage", Reason: "bucket already purged by hand"}, operatorHeaders())

	// Act
	_, err := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("SkipProjectDeletionTask: %v", err)
	}
	if len(ops.skipped) != 1 || ops.skipped[0] != [2]string{testProjectUUID, "storage"} {
		t.Fatalf("skipped = %v", ops.skipped)
	}
	if want := ([2]string{"operator-1", "bucket already purged by hand"}); ops.skipMeta[0] != want {
		t.Errorf("skipped by/reason = %v, want %v", ops.skipMeta[0], want)
	}
	e := requireOneAuditEvent(t, rec)
	if e.Action != "project.projects.deletionTaskSkipped" || e.ActorType != auditlog.ActorOperator || e.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("event = %+v", e)
	}
	var md struct {
		ServiceName string `json:"service_name"`
		Reason      string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(e.Metadata), &md); err != nil || md.ServiceName != "storage" || md.Reason != "bucket already purged by hand" {
		t.Errorf("metadata = %q (%v)", e.Metadata, err)
	}
}

func TestPlatformServer_SkipProjectDeletionTask_RejectsAnEmptyReasonWithoutSkipping(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)
	req := withHeaders(&projectv1.SkipProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "storage", Reason: "  "}, operatorHeaders())

	// Act
	_, err := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v (%v), want InvalidArgument", connect.CodeOf(err), err)
	}
	if len(ops.skipped) != 0 || len(rec.Events) != 0 {
		t.Errorf("skipped=%v events=%v, want none", ops.skipped, rec.Events)
	}
}

func TestPlatformServer_DeletionTaskRPCs_RejectMissingIdentifiers(t *testing.T) {
	for _, tc := range []struct{ name, projectID, serviceName string }{
		{"missing project", "", "build"},
		{"missing service", testProjectUUID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeDeletionTaskOperator{}
			srv := newDeletionTaskServer(t, ops, &fakeAuditRecorder{})

			// Act
			_, retryErr := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: tc.projectID, ServiceName: tc.serviceName}, operatorHeaders())))
			_, skipErr := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SkipProjectDeletionTaskRequest{ProjectId: tc.projectID, ServiceName: tc.serviceName, Reason: "r"}, operatorHeaders())))

			// Assert
			if connect.CodeOf(retryErr) != connect.CodeInvalidArgument || connect.CodeOf(skipErr) != connect.CodeInvalidArgument {
				t.Errorf("retry=%v skip=%v, want InvalidArgument", retryErr, skipErr)
			}
			if len(ops.retried)+len(ops.skipped) != 0 {
				t.Errorf("operator called: %v %v", ops.retried, ops.skipped)
			}
		})
	}
}

func TestPlatformServer_DeletionTaskRPCs_DenyCallersWithoutTheOperatorClaim(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)
	user := map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}

	// Act
	_, retryErr := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build"}, user)))
	_, skipErr := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SkipProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build", Reason: "r"}, user)))

	// Assert
	if connect.CodeOf(retryErr) != connect.CodePermissionDenied || connect.CodeOf(skipErr) != connect.CodePermissionDenied {
		t.Errorf("retry=%v skip=%v, want PermissionDenied", retryErr, skipErr)
	}
	if len(ops.retried)+len(ops.skipped) != 0 || len(rec.Events) != 0 {
		t.Errorf("operator called or audited for a non-operator")
	}
}

func TestPlatformServer_DeletionTaskRPCs_MapRepositoryErrorsToConnectCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"task missing", projectrepo.ErrNotFound, connect.CodeNotFound},
		{"task not failed", projectrepo.ErrTaskNotFailed, connect.CodeFailedPrecondition},
		{"unexpected", errors.New("boom"), connect.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops, rec := &fakeDeletionTaskOperator{err: tc.err}, &fakeAuditRecorder{}
			srv := newDeletionTaskServer(t, ops, rec)

			// Act
			_, retryErr := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build"}, operatorHeaders())))
			_, skipErr := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SkipProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build", Reason: "r"}, operatorHeaders())))

			// Assert: the attempt is audited as refused/errored, never as a success.
			if connect.CodeOf(retryErr) != tc.want || connect.CodeOf(skipErr) != tc.want {
				t.Errorf("retry=%v skip=%v, want %v", retryErr, skipErr, tc.want)
			}
			for _, e := range rec.Events {
				if e.Outcome == auditlog.OutcomeSuccess {
					t.Errorf("event %+v recorded as success for a failed call", e)
				}
			}
		})
	}
}

func TestPlatformServer_DeletionTaskRPCs_AreUnavailableWithoutAnOperatorWiring(t *testing.T) {
	// Arrange: NewPlatformServer without WithDeletionTaskOperator.
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, retryErr := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build"}, operatorHeaders())))

	// Assert: a wiring gap is an explicit error, not a nil-pointer panic.
	if connect.CodeOf(retryErr) != connect.CodeUnimplemented {
		t.Errorf("code = %v, want Unimplemented", connect.CodeOf(retryErr))
	}
}

func TestPlatformServer_DeletionTaskRPCs_RejectAMalformedProjectID(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)

	// Act
	_, retryErr := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: "not-a-uuid", ServiceName: "build"}, operatorHeaders())))
	_, skipErr := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.SkipProjectDeletionTaskRequest{ProjectId: "not-a-uuid", ServiceName: "build", Reason: "r"}, operatorHeaders())))

	// Assert: rejected before reaching the store, not as an Internal uuid-syntax error.
	if connect.CodeOf(retryErr) != connect.CodeInvalidArgument || connect.CodeOf(skipErr) != connect.CodeInvalidArgument {
		t.Errorf("retry=%v skip=%v, want InvalidArgument", retryErr, skipErr)
	}
	if len(ops.retried)+len(ops.skipped) != 0 {
		t.Errorf("store called for a malformed project_id")
	}
}

func TestPlatformServer_DeletionTaskRPCs_DoNotLeakUnexpectedErrorText(t *testing.T) {
	// Arrange
	ops := &fakeDeletionTaskOperator{err: errors.New("pgx: secret detail")}
	srv := newDeletionTaskServer(t, ops, &fakeAuditRecorder{})

	// Act
	_, err := srv.RetryProjectDeletionTask(connecttest.WithRequest(t, context.Background(), withHeaders(&projectv1.RetryProjectDeletionTaskRequest{ProjectId: testProjectUUID, ServiceName: "build"}, operatorHeaders())))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal || strings.Contains(err.Error(), "secret detail") {
		t.Errorf("err = %v, want Internal without the underlying text", err)
	}
}

func TestPlatformServer_SkipProjectDeletionTask_RejectsAReasonOverTheStoredLimit(t *testing.T) {
	// Arrange
	ops, rec := &fakeDeletionTaskOperator{}, &fakeAuditRecorder{}
	srv := newDeletionTaskServer(t, ops, rec)
	req := withHeaders(&projectv1.SkipProjectDeletionTaskRequest{
		ProjectId: testProjectUUID, ServiceName: "storage", Reason: strings.Repeat("x", project.MaxDeletionFailureReasonBytes+1)}, operatorHeaders())

	// Act
	_, err := srv.SkipProjectDeletionTask(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want InvalidArgument", err)
	}
	if len(ops.skipped) != 0 {
		t.Errorf("skipped = %v, want none", ops.skipped)
	}
}
