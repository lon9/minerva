package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/etag"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

func newAuditedServerWithServices(envs *fakeEnvironmentService, enablements *fakeServiceEnablementService, authz *fakePermissionChecker, rec auditlog.Recorder) *project.Server {
	return project.NewServer(&fakeProjectService{}, envs, enablements, authz, project.WithAuditRecorder(rec))
}

// outcomeCases are the four ways a mutating RPC can end that the audit trail
// must tell apart (IMP-26): done, refused, the permission check down, failed.
type outcomeCase struct {
	name        string
	authz       *fakePermissionChecker
	serviceErr  error
	wantOutcome auditlog.Outcome
	wantCode    connect.Code // 0: the RPC succeeds
	wantCalled  bool
}

func outcomeCases() []outcomeCase {
	return []outcomeCase{
		{name: "success", authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeSuccess, wantCalled: true},
		{name: "permission denied", authz: newDenyAllPermissionChecker(), wantOutcome: auditlog.OutcomeDenied, wantCode: connect.CodePermissionDenied},
		{name: "authz unreachable is an error, not a denial", authz: &fakePermissionChecker{Err: errors.New("authz down")}, wantOutcome: auditlog.OutcomeError, wantCode: connect.CodePermissionDenied},
		{name: "service failure", authz: newAllowAllPermissionChecker(), serviceErr: errors.New("db down"), wantOutcome: auditlog.OutcomeError, wantCode: connect.CodeInternal, wantCalled: true},
	}
}

func assertRPCResult(t *testing.T, err error, wantCode connect.Code) {
	t.Helper()
	if wantCode == 0 && err != nil {
		t.Fatalf("RPC: %v", err)
	}
	if wantCode != 0 && connect.CodeOf(err) != wantCode {
		t.Fatalf("RPC err = %v, want code %v", err, wantCode)
	}
}

func TestServer_CreateEnvironment_RecordsOutcomePerResult(t *testing.T) {
	for _, tt := range outcomeCases() {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			envs := &fakeEnvironmentService{err: tt.serviceErr, createResult: projectrepo.Environment{ID: "env-1", ProjectID: testProjectUUID, Name: "prod"}}
			s := newAuditedServerWithServices(envs, &fakeServiceEnablementService{}, tt.authz, rec)

			// Act
			_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: testProjectUUID, Name: "prod"})))

			// Assert
			assertRPCResult(t, err, tt.wantCode)
			got := requireOneAuditEvent(t, rec)
			if got.Action != "project.environments.create" || got.ResourceType != "environment" || got.ProjectID != testProjectUUID ||
				got.Outcome != tt.wantOutcome || got.ActorID != "user-1" {
				t.Errorf("event = %+v, want create/environment/%s in project %s", got, tt.wantOutcome, testProjectUUID)
			}
			if tt.wantOutcome == auditlog.OutcomeSuccess && got.ResourceID != "env-1" {
				t.Errorf("ResourceID = %q, want the new Environment's ID", got.ResourceID)
			}
			if called := envs.gotCreateProjectID != ""; called != tt.wantCalled {
				t.Errorf("service CreateEnvironment called = %v, want %v", called, tt.wantCalled)
			}
		})
	}
}

func TestServer_UpdateEnvironment_RecordsOutcomePerResult(t *testing.T) {
	for _, tt := range outcomeCases() {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			current := projectrepo.Environment{ID: "env-1", ProjectID: testProjectUUID, Name: "old"}
			envs := &fakeEnvironmentService{getResult: current, updateErr: tt.serviceErr, updateResult: projectrepo.Environment{ID: "env-1", ProjectID: testProjectUUID, Name: "new"}}
			s := newAuditedServerWithServices(envs, &fakeServiceEnablementService{}, tt.authz, rec)
			req := withCallerHeaders(&projectv1.UpdateEnvironmentRequest{
				ProjectId: testProjectUUID, EnvironmentId: "env-1",
				Resource:   &projectv1.Environment{Name: "new", Etag: etag.FromTime(current.UpdatedAt)},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
			})

			// Act
			_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			assertRPCResult(t, err, tt.wantCode)
			got := requireOneAuditEvent(t, rec)
			if got.Action != "project.environments.update" || got.ResourceType != "environment" || got.ResourceID != "env-1" ||
				got.ProjectID != testProjectUUID || got.Outcome != tt.wantOutcome {
				t.Errorf("event = %+v, want update/environment/env-1/%s", got, tt.wantOutcome)
			}
		})
	}
}

func TestServer_DeleteEnvironment_RecordsOutcomePerResult(t *testing.T) {
	for _, tt := range outcomeCases() {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			envs := &fakeEnvironmentService{err: tt.serviceErr, getResult: projectrepo.Environment{ID: "env-1", ProjectID: testProjectUUID}}
			s := newAuditedServerWithServices(envs, &fakeServiceEnablementService{}, tt.authz, rec)

			// Act
			_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: testProjectUUID, EnvironmentId: "env-1"})))

			// Assert
			assertRPCResult(t, err, tt.wantCode)
			got := requireOneAuditEvent(t, rec)
			if got.Action != "project.environments.delete" || got.ResourceType != "environment" || got.ResourceID != "env-1" ||
				got.ProjectID != testProjectUUID || got.Outcome != tt.wantOutcome {
				t.Errorf("event = %+v, want delete/environment/env-1/%s", got, tt.wantOutcome)
			}
			if called := envs.gotDeleteID != ""; called != tt.wantCalled {
				t.Errorf("service DeleteEnvironment called = %v, want %v", called, tt.wantCalled)
			}
		})
	}
}

func TestServer_EnableService_RecordsOutcomePerResult(t *testing.T) {
	for _, tt := range outcomeCases() {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			enablements := &fakeServiceEnablementService{enableErr: tt.serviceErr}
			s := newAuditedServerWithServices(&fakeEnvironmentService{}, enablements, tt.authz, rec)

			// Act
			_, err := s.EnableService(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.EnableServiceRequest{ProjectId: testProjectUUID, ServiceName: "database"})))

			// Assert
			assertRPCResult(t, err, tt.wantCode)
			got := requireOneAuditEvent(t, rec)
			if got.Action != "project.services.enable" || got.ResourceType != "service" || got.ResourceID != "database" ||
				got.ProjectID != testProjectUUID || got.Outcome != tt.wantOutcome {
				t.Errorf("event = %+v, want enable/service/database/%s", got, tt.wantOutcome)
			}
		})
	}
}

func TestServer_DisableService_RecordsOutcomePerResult(t *testing.T) {
	for _, tt := range outcomeCases() {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			enablements := &fakeServiceEnablementService{disableErr: tt.serviceErr}
			s := newAuditedServerWithServices(&fakeEnvironmentService{}, enablements, tt.authz, rec)

			// Act
			_, err := s.DisableService(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DisableServiceRequest{ProjectId: testProjectUUID, ServiceName: "database"})))

			// Assert
			assertRPCResult(t, err, tt.wantCode)
			got := requireOneAuditEvent(t, rec)
			if got.Action != "project.services.disable" || got.ResourceType != "service" || got.ResourceID != "database" ||
				got.ProjectID != testProjectUUID || got.Outcome != tt.wantOutcome {
				t.Errorf("event = %+v, want disable/service/database/%s", got, tt.wantOutcome)
			}
		})
	}
}

// A refused caller controls project_id, so a value that cannot be a Project
// must not become an audit scope (same rule as DeleteProject).
func TestServer_EnvironmentAndServiceRPCs_RecordNothingForAnIDThatCannotBeAProject(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedServerWithServices(&fakeEnvironmentService{}, &fakeServiceEnablementService{}, newDenyAllPermissionChecker(), rec)
	ctx := context.Background()

	// Act
	_, _ = s.CreateEnvironment(connecttest.WithRequest(t, ctx, withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "not-a-uuid", Name: "x"})))
	_, _ = s.EnableService(connecttest.WithRequest(t, ctx, withCallerHeaders(&projectv1.EnableServiceRequest{ProjectId: "not-a-uuid", ServiceName: "x"})))

	// Assert
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want nothing", rec.Events)
	}
}
