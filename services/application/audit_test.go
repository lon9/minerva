package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func newAuditedServer(ops *fakeApplicationOps, authz *authztest.FakePermissionChecker) (*application.Server, *captureRecorder) {
	rec := &captureRecorder{}
	return application.NewServer(ops, authz, application.WithAuditRecorder(rec)), rec
}

func TestServer_CreateApplication_RecordsAuditEventInTheProjectScope(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "web",
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "application.applications.create", e.Action)
	require.Equal(t, "application", e.ResourceType)
	require.Equal(t, "app-aaaaaaaaaa", e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, "user-1", e.ActorID)
	require.Equal(t, auditlog.ActorUser, e.ActorType)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
	require.Equal(t, testEnvID, meta["environment_id"])
	require.Equal(t, "web", meta["display_name"])
}

func TestServer_UpdateAndDeleteApplication_RecordAuditEvents(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, errUpdate := s.UpdateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.UpdateApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
		Resource: &applicationv1.Application{DisplayName: "renamed"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})))
	_, errDelete := s.DeleteApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.DeleteApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, errUpdate)
	require.NoError(t, errDelete)
	require.Len(t, rec.events, 2)
	require.Equal(t, "application.applications.update", rec.events[0].Action)
	require.Equal(t, "application.applications.delete", rec.events[1].Action)
	require.Equal(t, "app-aaaaaaaaaa", rec.events[1].ResourceID)
}

func TestServer_SuspendAndResumeApplication_RecordAuditEvents(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{app: sampleApplication()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, errSuspend := s.SuspendApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.SuspendApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))
	_, errResume := s.ResumeApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ResumeApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, errSuspend)
	require.NoError(t, errResume)
	require.Len(t, rec.events, 2)
	require.Equal(t, "application.applications.suspend", rec.events[0].Action)
	require.Equal(t, "application.applications.resume", rec.events[1].Action)
	require.Equal(t, "app-aaaaaaaaaa", rec.events[0].ResourceID)
	require.Equal(t, testProject, rec.events[0].ProjectID)
}

func TestServer_DoesNotRecordAuditEventForFailedOrDeniedOperations(t *testing.T) {
	// Arrange: a denied caller and a failing operation.
	deniedServer, deniedRec := newAuditedServer(&fakeApplicationOps{app: sampleApplication()}, authztest.NewDenyAllPermissionChecker())
	failingServer, failingRec := newAuditedServer(&fakeApplicationOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker())
	req := func() *applicationv1.DeleteApplicationRequest {
		return withCaller(&applicationv1.DeleteApplicationRequest{ProjectId: testProject, ApplicationId: "app-aaaaaaaaaa"})
	}

	// Act
	_, deniedErr := deniedServer.DeleteApplication(connecttest.WithRequest(t, context.Background(), req()))
	_, failedErr := failingServer.DeleteApplication(connecttest.WithRequest(t, context.Background(), req()))

	// Assert
	require.Error(t, deniedErr)
	require.Error(t, failedErr)
	require.Empty(t, deniedRec.events)
	require.Empty(t, failingRec.events)
}

func TestServer_AuditMetadataBoundsCallerControlledDisplayName(t *testing.T) {
	// Arrange: the writer drops an event over 16 KiB and never resends it.
	app := sampleApplication()
	app.Spec.DisplayName = strings.Repeat("あ", 500)
	s, rec := newAuditedServer(&fakeApplicationOps{app: app}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateApplicationRequest{ProjectId: testProject, DisplayName: "x"})))

	// Assert
	require.NoError(t, err)
	var meta struct {
		DisplayName string `json:"display_name"`
	}
	require.NoError(t, json.Unmarshal([]byte(rec.events[0].Metadata), &meta))
	require.LessOrEqual(t, len(meta.DisplayName), 256)
	require.True(t, strings.HasPrefix(strings.Repeat("あ", 500), meta.DisplayName), "truncation must not split a rune")
}

func TestServer_RotateWebhookSecret_RecordsAnAuditEventWithoutTheSecret(t *testing.T) {
	// Arrange
	ops := &fakeApplicationOps{secret: "s3cret-value"}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.RotateWebhookSecret(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.RotateWebhookSecretRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, "application.applications.rotateWebhookSecret", rec.events[0].Action)
	require.Equal(t, "app-aaaaaaaaaa", rec.events[0].ResourceID)
	require.NotContains(t, rec.events[0].Metadata, "s3cret-value")
}

func TestServer_SetAutoActivate_RecordsAnEnvironmentAuditEventWithTheNewValue(t *testing.T) {
	// Arrange
	s, rec := newAuditedServer(&fakeApplicationOps{}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.SetAutoActivate(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.SetAutoActivateRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, AutoActivate: true,
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, "application.environments.setAutoActivate", rec.events[0].Action)
	require.Equal(t, "environment", rec.events[0].ResourceType)
	require.Equal(t, testEnvID, rec.events[0].ResourceID)
	require.Equal(t, testProject, rec.events[0].ProjectID)
	require.Contains(t, rec.events[0].Metadata, `"auto_activate":true`)
}

func TestServer_UpdateApplication_AuditMetadataCarriesTheAccessAuthMode(t *testing.T) {
	// Arrange
	app := sampleApplication()
	app.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthPublic}
	s, rec := newAuditedServer(&fakeApplicationOps{app: app}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.UpdateApplication(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.UpdateApplicationRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, ApplicationId: "app-aaaaaaaaaa",
		Resource:   &applicationv1.Application{AccessAuth: applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"access_auth"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.JSONEq(t, `{"environment_id":"`+testEnvID+`","display_name":"web","access_auth":"Public"}`, rec.events[0].Metadata)
}
