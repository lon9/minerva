package ai_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/lon9/minerva/db/airepo"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai"
)

func TestCreate_VerifiesBothModelsWithTheTrimmedKeyAndRecordsSuccess(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	req := createProjectReq(uuid.New().String())
	req.ApiKey = "  " + testAPIKey + "\n"

	// Act
	resp, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []ai.VerifyTarget{
		{Provider: airepo.ProviderAnthropic, APIKey: testAPIKey, Model: "fast-m"},
		{Provider: airepo.ProviderAnthropic, APIKey: testAPIKey, Model: "smart-m"},
	}, f.verify.calls)
	require.NotNil(t, resp.GetLastVerifyTime())
	require.Empty(t, resp.GetLastError())
}

func TestCreate_ProbesASharedModelOnce(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	req := createProjectReq(uuid.New().String())
	req.SmartModel = req.FastModel

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "u1", false)))

	require.NoError(t, err)
	require.Len(t, f.verify.calls, 1)
}

func TestCreate_FailedVerificationIsNotSavedAndDoesNotLeakTheKey(t *testing.T) {
	// Arrange: a provider error that echoes the key back.
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	f.verify.err = errors.New("401 invalid x-api-key " + testAPIKey)

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodeInvalidArgument)
	require.Contains(t, err.Error(), "verification failed")
	require.NotContains(t, err.Error(), testAPIKey)
	require.Zero(t, f.store.writes)
	require.Empty(t, f.store.rows)
}

func TestCreate_DeniedCallerNeverTriggersAProviderCall(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsRead}, nil)

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	requireCode(t, err, connect.CodePermissionDenied)
	require.Empty(t, f.verify.calls)
}

func TestCreate_InvalidInputNeverTriggersAProviderCall(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	req := createProjectReq(uuid.New().String())
	req.ApiKey = ""

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "u1", false)))

	requireCode(t, err, connect.CodeInvalidArgument)
	require.Empty(t, f.verify.calls)
}

func TestUpdate_VerifiesWhenKeyOrModelsChangeAndUsesTheStoredKeyOtherwise(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	f.verify.calls = nil

	// Act: models change, key kept.
	_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{FastModel: "f2", SmartModel: "s2"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []ai.VerifyTarget{
		{Provider: airepo.ProviderAnthropic, APIKey: testAPIKey, Model: "f2"},
		{Provider: airepo.ProviderAnthropic, APIKey: testAPIKey, Model: "s2"},
	}, f.verify.calls)

	// Act: new key.
	f.verify.calls = nil
	_, err = f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{ApiKey: "sk-new", FastModel: "f2", SmartModel: "s2"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"api_key", "fast_model", "smart_model"}}}), "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "sk-new", f.verify.calls[0].APIKey)
}

func TestUpdate_NothingChangedSkipsTheProviderCall(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	f.verify.calls = nil

	_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{FastModel: "fast-m", SmartModel: "smart-m"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "u1", false)))

	require.NoError(t, err)
	require.Empty(t, f.verify.calls)
}

func TestUpdate_FailedVerificationKeepsTheStoredCredential(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	before := f.store.rows[id]
	writes := f.store.writes
	f.verify.err = errors.New("model not found")

	// Act
	_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{ApiKey: "sk-bad", FastModel: "typo", SmartModel: "smart-m"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"api_key", "fast_model", "smart_model"}}}), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodeInvalidArgument)
	require.Equal(t, writes, f.store.writes)
	require.Equal(t, before, f.store.rows[id])
}

func TestVerify_RecordsSuccessAndClearsThePreviousError(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	row := f.store.rows[id]
	row.LastError = "old failure"
	f.store.rows[id] = row
	f.verify.calls = nil

	// Act
	resp, err := f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: id}, "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Len(t, f.verify.calls, 2)
	require.Equal(t, testAPIKey, f.verify.calls[0].APIKey, "the stored key is opened with the row's AAD")
	require.Empty(t, resp.GetLastError())
	require.NotNil(t, resp.GetLastVerifyTime())
}

func TestVerify_FailureIsStateNotAnRPCErrorAndKeepsLastSuccess(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	lastOK := f.store.rows[id].LastVerifiedAt
	require.NotNil(t, lastOK)
	f.verify.err = errors.New("401 unauthorized: " + testAPIKey)

	// Act
	resp, err := f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: id}, "u1", false)))

	// Assert
	require.NoError(t, err)
	require.Contains(t, resp.GetLastError(), "401 unauthorized")
	require.NotContains(t, protojson.Format(resp), testAPIKey)
	require.Equal(t, lastOK.Unix(), resp.GetLastVerifyTime().AsTime().Unix())
	require.NotContains(t, f.store.rows[id].LastError, testAPIKey)
}

func TestVerify_LongProviderErrorIsTruncated(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	f.verify.err = errors.New(strings.Repeat("x", 10_000))

	resp, err := f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: id}, "u1", false)))

	require.NoError(t, err)
	require.LessOrEqual(t, len(resp.GetLastError()), 512)
	require.NotEmpty(t, resp.GetLastError())
}

func TestVerify_UnknownIDIsNotFoundWithoutAProviderCall(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)

	_, err := f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: uuid.New().String()}, "u1", false)))

	requireCode(t, err, connect.CodeNotFound)
	require.Empty(t, f.verify.calls)
}

func TestVerify_OrganizationCredentialRequiresOwner(t *testing.T) {
	orgID := uuid.New().String()
	f := newFixture(t, nil, map[string]string{orgID + "/owner": "owner", orgID + "/member": "member"})
	req := createProjectReq(orgID)
	req.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "owner", false)))
	require.NoError(t, err)
	f.verify.calls = nil

	_, err = f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: created.GetAiCredentialId()}, "member", false)))

	requireCode(t, err, connect.CodePermissionDenied)
	require.Empty(t, f.verify.calls)
}

func TestOperatorVerify_RequiresOperatorAndOnlyTouchesTheOperatorRow(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	projectRowID := seed(t, f, uuid.New().String())
	created, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey, FastModel: "f", SmartModel: "s"}, "op", true)))
	require.NoError(t, err)
	require.NotNil(t, created.GetLastVerifyTime(), "operator create verifies too")
	f.verify.calls = nil

	// Act / Assert: non-operator refused.
	_, err = f.op.VerifyOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: created.GetAiCredentialId()}, "u1", false)))
	requireCode(t, err, connect.CodePermissionDenied)
	require.Empty(t, f.verify.calls)

	// Act / Assert: a tenant row is not reachable here.
	_, err = f.op.VerifyOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: projectRowID}, "op", true)))
	requireCode(t, err, connect.CodeNotFound)

	// Act / Assert: the operator row verifies.
	resp, err := f.op.VerifyOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: created.GetAiCredentialId()}, "op", true)))
	require.NoError(t, err)
	require.NotNil(t, resp.GetLastVerifyTime())
}

func TestTenantVerify_CannotReachTheOperatorRow(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	created, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey, FastModel: "f", SmartModel: "s"}, "op", true)))
	require.NoError(t, err)

	_, err = f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: created.GetAiCredentialId()}, "u1", false)))

	requireCode(t, err, connect.CodeNotFound)
}

func TestUpdate_ChangingBaseURLWithoutANewKeyIsRejectedAndNeverSendsTheStoredKey(t *testing.T) {
	// Arrange: a credential whose stored key must only ever go to its verified endpoint.
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(openaiReq(uuid.New().String(), "https://api.example.com/v1", testAPIKey), "u1", false)))
	require.NoError(t, err)
	id := created.GetAiCredentialId()
	before := f.store.rows[id]
	writes := f.store.writes
	f.verify.calls = nil

	// Act: only the endpoint changes; no api_key supplied.
	_, err = f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{BaseUrl: "https://example.com/v1", FastModel: "fast-m", SmartModel: "smart-m"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"base_url", "fast_model", "smart_model"}}}), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodeInvalidArgument)
	require.Empty(t, f.verify.calls, "the stored key must not be probed against a new endpoint")
	require.Equal(t, writes, f.store.writes)
	require.Equal(t, before, f.store.rows[id])
}

func TestUpdate_ChangingBaseURLWithANewKeyVerifiesTheNewKeyAgainstTheNewEndpoint(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(openaiReq(uuid.New().String(), "https://api.example.com/v1", testAPIKey), "u1", false)))
	require.NoError(t, err)
	f.verify.calls = nil

	// Act
	_, err = f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: created.GetAiCredentialId(), Resource: &aiv1.AiCredential{BaseUrl: "https://example.com/v1", ApiKey: "sk-new", FastModel: "fast-m", SmartModel: "smart-m"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"base_url", "api_key", "fast_model", "smart_model"}}}), "u1", false)))

	// Assert
	require.NoError(t, err)
	require.NotEmpty(t, f.verify.calls)
	for _, call := range f.verify.calls {
		require.Equal(t, "https://example.com/v1", call.BaseURL)
		require.Equal(t, "sk-new", call.APIKey)
	}
}
