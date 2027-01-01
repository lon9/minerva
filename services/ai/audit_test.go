package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/stretchr/testify/require"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai"
)

const testInternalProjectID = "00000000-0000-0000-0000-000000000000"

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func newAuditedFixture(t *testing.T, allow []string, roles map[string]string) (*fixture, *captureRecorder) {
	t.Helper()
	f := newFixture(t, allow, roles)
	rec := &captureRecorder{}
	auditor := ai.NewCredentialAuditor(rec, testInternalProjectID)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	core := ai.NewCredentialCore(f.store, f.keyring, testPolicy(), f.verify)
	f.srv = ai.NewConnectServer(core, f.checker, fakeRoles{roles: roles}, logger, ai.WithAuditor(auditor))
	f.op = ai.NewOperatorConnectServer(core, logger, ai.WithOperatorAuditor(auditor))
	return f, rec
}

func auditMeta(t *testing.T, e auditlog.Event) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(e.Metadata), &m))
	return m
}

func TestAudit_ProjectCredentialCreateIsScopedToTheProjectAndOmitsTheKey(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	projectID := uuid.New().String()

	// Act
	resp, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, projectID, e.ProjectID)
	require.Equal(t, auditlog.ActorUser, e.ActorType)
	require.Equal(t, "u1", e.ActorID)
	require.Equal(t, "ai.credentials.create", e.Action)
	require.Equal(t, "ai_credential", e.ResourceType)
	require.Equal(t, resp.GetAiCredentialId(), e.ResourceID)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	meta := auditMeta(t, e)
	require.Equal(t, "project", meta["scope"])
	require.Equal(t, "anthropic", meta["provider"])
	require.Equal(t, "fast-m", meta["fast_model"])
	require.NotContains(t, e.Metadata, testAPIKey)
}

func TestAudit_OrganizationCredentialIsRecordedUnderThePlatformScopeWithTheOrganization(t *testing.T) {
	// Arrange
	orgID := uuid.New().String()
	f, rec := newAuditedFixture(t, nil, map[string]string{orgID + "/u1": "owner"})
	req := createProjectReq(orgID)
	req.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, testInternalProjectID, rec.events[0].ProjectID)
	meta := auditMeta(t, rec.events[0])
	require.Equal(t, "organization", meta["scope"])
	require.Equal(t, orgID, meta["organization_id"])
}

func TestAudit_OperatorCredentialIsAttributedToTheOperator(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, nil, nil)

	// Act
	_, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey, FastModel: "f", SmartModel: "s",
	}, "op1", true)))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, testInternalProjectID, e.ProjectID)
	require.Equal(t, auditlog.ActorOperator, e.ActorType)
	require.Equal(t, "ai.credentials.create", e.Action)
	require.Equal(t, "operator", auditMeta(t, e)["scope"])
}

func TestAudit_UpdateRecordsWhetherTheKeyChangedWithoutRecordingIt(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))
	require.NoError(t, err)
	rec.events = nil

	// Act
	_, err = f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: created.GetAiCredentialId(), Resource: &aiv1.AiCredential{ApiKey: "sk-another-secret-key-9999", FastModel: "fast-m", SmartModel: "smart-m"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"api_key", "fast_model", "smart_model"}}}), "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "ai.credentials.update", e.Action)
	require.Equal(t, true, auditMeta(t, e)["key_changed"])
	require.NotContains(t, e.Metadata, "sk-another-secret-key-9999")
}

func TestAudit_DeleteAndEnableDisableAreRecordedAsDistinctActions(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate, ai.PermissionCredentialsDelete}, nil)
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))
	require.NoError(t, err)
	id := created.GetAiCredentialId()
	rec.events = nil

	// Act
	_, err = f.srv.SetAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: id, Enabled: false}, "u1", false)))
	require.NoError(t, err)
	_, err = f.srv.SetAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: id, Enabled: true}, "u1", false)))
	require.NoError(t, err)
	_, err = f.srv.DeleteAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: id}, "u1", false)))
	require.NoError(t, err)

	// Assert
	var actions []string
	for _, e := range rec.events {
		actions = append(actions, e.Action)
		require.Equal(t, id, e.ResourceID)
	}
	require.Equal(t, []string{"ai.credentials.disable", "ai.credentials.enable", "ai.credentials.delete"}, actions)
}

func TestAudit_DeniedRequestsRecordOnlyTheDeniedEvent(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, []string{ai.PermissionCredentialsRead}, nil)

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Len(t, rec.events, 1)
	require.Equal(t, auditlog.OutcomeDenied, rec.events[0].Outcome)
	require.Equal(t, ai.PermissionCredentialsCreate, rec.events[0].Action)
}

func TestAudit_RejectedVerificationOnCreateIsRecordedAsAnErrorWithoutTheKey(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	f.verify.err = errors.New("401 invalid key " + testAPIKey)
	projectID := uuid.New().String()

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodeInvalidArgument)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "ai.credentials.create", e.Action)
	require.Equal(t, auditlog.OutcomeError, e.Outcome)
	require.Equal(t, projectID, e.ProjectID)
	require.Empty(t, e.ResourceID)
	require.Contains(t, auditMeta(t, e)["error"], "401 invalid key")
	require.NotContains(t, e.Metadata, testAPIKey)
}

func TestAudit_VerifyRecordsSuccessOrTheProviderFailure(t *testing.T) {
	// Arrange
	f, rec := newAuditedFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))
	require.NoError(t, err)
	id := created.GetAiCredentialId()
	rec.events = nil

	// Act
	_, err = f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: id}, "u1", false)))
	require.NoError(t, err)
	f.verify.err = errors.New("provider returned 500")
	_, err = f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: id}, "u1", false)))
	require.NoError(t, err)

	// Assert
	require.Len(t, rec.events, 2)
	require.Equal(t, "ai.credentials.verify", rec.events[0].Action)
	require.Equal(t, auditlog.OutcomeSuccess, rec.events[0].Outcome)
	require.Equal(t, auditlog.OutcomeError, rec.events[1].Outcome)
	require.Contains(t, auditMeta(t, rec.events[1])["error"], "provider returned 500")
}

func TestAudit_ServersWithoutAnAuditorStillWork(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	// Assert
	require.NoError(t, err)
}
