package ai_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/ai"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const testAPIKey = "sk-super-secret-key-0123456789"

// memStore is an in-memory ai.CredentialStore.
type memStore struct {
	rows      map[string]airepo.Credential
	createErr error
	writes    int
}

func newMemStore() *memStore { return &memStore{rows: map[string]airepo.Credential{}} }

func (m *memStore) Create(_ context.Context, in airepo.NewCredential) (airepo.Credential, error) {
	if m.createErr != nil {
		return airepo.Credential{}, m.createErr
	}
	for _, r := range m.rows {
		if r.Scope == in.Scope && r.ScopeID == in.ScopeID {
			return airepo.Credential{}, airepo.ErrScopeTaken
		}
	}
	m.writes++
	c := airepo.Credential{
		ID: in.ID, Scope: in.Scope, ScopeID: in.ScopeID, Provider: in.Provider, BaseURL: in.BaseURL,
		Secret: in.Secret, FastModel: in.FastModel, SmartModel: in.SmartModel, Enabled: true,
		CreatedBy: in.CreatedBy, CreatedAt: time.Unix(1, 0), UpdatedAt: time.Unix(1, 0),
	}
	m.rows[c.ID] = c
	return c, nil
}

func (m *memStore) Get(_ context.Context, id string) (airepo.Credential, error) {
	c, ok := m.rows[id]
	if !ok {
		return airepo.Credential{}, airepo.ErrNotFound
	}
	return c, nil
}

func (m *memStore) GetByScope(_ context.Context, scope, scopeID string) (airepo.Credential, error) {
	for _, r := range m.rows {
		if r.Scope == scope && r.ScopeID == scopeID {
			return r, nil
		}
	}
	return airepo.Credential{}, airepo.ErrNotFound
}

func (m *memStore) Update(_ context.Context, id string, in airepo.UpdateCredential, expected airepo.Credential) (airepo.Credential, error) {
	c, ok := m.rows[id]
	if !ok {
		return airepo.Credential{}, airepo.ErrNotFound
	}
	if ai.CredentialETag(c) != ai.CredentialETag(expected) {
		return airepo.Credential{}, etag.ErrMismatch
	}
	m.writes++
	c.BaseURL, c.FastModel, c.SmartModel = in.BaseURL, in.FastModel, in.SmartModel
	if in.Secret != nil {
		c.Secret = *in.Secret
	}
	m.rows[id] = c
	return c, nil
}

func (m *memStore) SetEnabled(_ context.Context, id string, enabled bool) (airepo.Credential, error) {
	c, ok := m.rows[id]
	if !ok {
		return airepo.Credential{}, airepo.ErrNotFound
	}
	m.writes++
	c.Enabled = enabled
	m.rows[id] = c
	return c, nil
}

func (m *memStore) RecordVerification(_ context.Context, id string, verifiedAt *time.Time, lastError string) (airepo.Credential, error) {
	c, ok := m.rows[id]
	if !ok {
		return airepo.Credential{}, airepo.ErrNotFound
	}
	if verifiedAt != nil {
		c.LastVerifiedAt = verifiedAt
	}
	c.LastError = lastError
	m.rows[id] = c
	return c, nil
}

// fakeVerifier records every probe and fails with err when set.
type fakeVerifier struct {
	err   error
	calls []ai.VerifyTarget
}

func (f *fakeVerifier) Verify(_ context.Context, t ai.VerifyTarget) error {
	f.calls = append(f.calls, t)
	return f.err
}

func (m *memStore) Delete(_ context.Context, id string) error {
	if _, ok := m.rows[id]; !ok {
		return airepo.ErrNotFound
	}
	m.writes++
	delete(m.rows, id)
	return nil
}

// fakeChecker allows exactly the permission keys in allow.
type fakeChecker struct {
	allow map[string]bool
	err   error
	calls []*iamv1.CheckPermissionRequest
}

func (f *fakeChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.CheckPermissionResponse{Allowed: f.allow[in.GetPermissionKey()]}, nil
}

// fakeRoles maps "orgID/principalID" to a role; absent means not a member.
type fakeRoles struct {
	roles map[string]string
	err   error
}

func (f fakeRoles) OrganizationRole(_ context.Context, orgID, principalID string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.roles[orgID+"/"+principalID], nil
}

type fixture struct {
	srv     *ai.ConnectServer
	op      *ai.OperatorConnectServer
	store   *memStore
	checker *fakeChecker
	keyring *secretbox.Keyring
	verify  *fakeVerifier
}

func newFixture(t *testing.T, allow []string, roles map[string]string) *fixture {
	t.Helper()
	keyring, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": []byte(strings.Repeat("k", 32))})
	require.NoError(t, err)
	f := &fixture{store: newMemStore(), keyring: keyring, checker: &fakeChecker{allow: map[string]bool{}}, verify: &fakeVerifier{}}
	for _, k := range allow {
		f.checker.allow[k] = true
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	core := ai.NewCredentialCore(f.store, keyring, testPolicy(), f.verify)
	f.srv = ai.NewConnectServer(core, f.checker, fakeRoles{roles: roles}, logger)
	f.op = ai.NewOperatorConnectServer(core, logger)
	return f
}

func userReq[T any](msg *T, principalID string, operator bool) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, principalID)
	if operator {
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	}
	return req
}

func createProjectReq(projectID string) *aiv1.CreateAiCredentialRequest {
	return &aiv1.CreateAiCredentialRequest{
		Scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT, ScopeId: projectID,
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey,
		FastModel: "fast-m", SmartModel: "smart-m",
	}
}

func requireCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	require.Error(t, err)
	require.Equal(t, want, connect.CodeOf(err), err.Error())
}

func TestCreate_Project_DeniedWithoutWritePermission(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsRead}, nil)

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Zero(t, f.store.writes)
}

func TestCreate_Project_DeniedWhenPermissionCheckFails(t *testing.T) {
	// Arrange
	f := newFixture(t, nil, nil)
	f.checker.err = errors.New("authz down")

	// Act
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Zero(t, f.store.writes)
}

func TestCreate_Project_SealsKeyAndNeverReturnsIt(t *testing.T) {
	// Arrange
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	projectID := uuid.New().String()

	// Act
	resp, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))

	// Assert
	require.NoError(t, err)
	require.True(t, resp.GetApiKeySet())
	require.Equal(t, projectID, f.checker.calls[0].GetProjectId())
	require.Equal(t, ai.PermissionCredentialsCreate, f.checker.calls[0].GetPermissionKey())
	require.NotContains(t, protojson.Format(resp), testAPIKey)
	row := f.store.rows[resp.GetAiCredentialId()]
	require.Equal(t, "u1", row.CreatedBy)
	require.NotContains(t, string(row.Secret.Ciphertext), testAPIKey)
	opened, err := f.keyring.Open(row.Secret, airepo.CredentialSecretAAD(airepo.ScopeProject, projectID, row.ID))
	require.NoError(t, err)
	require.Equal(t, testAPIKey, string(opened))
}

func TestCreate_Organization_OnlyOwnersMayManage(t *testing.T) {
	orgID, otherOrg := uuid.New().String(), uuid.New().String()
	tests := []struct {
		name      string
		roles     map[string]string
		rolesErr  error
		principal string
		want      connect.Code
	}{
		{name: "owner", roles: map[string]string{orgID + "/u1": "owner"}, principal: "u1"},
		{name: "member is refused", roles: map[string]string{orgID + "/u1": "member"}, principal: "u1", want: connect.CodePermissionDenied},
		{name: "owner of another organization is refused", roles: map[string]string{otherOrg + "/u1": "owner"}, principal: "u1", want: connect.CodePermissionDenied},
		{name: "non member is refused", roles: nil, principal: "u1", want: connect.CodePermissionDenied},
		{name: "role lookup failure fails closed", rolesErr: errors.New("org down"), principal: "u1", want: connect.CodePermissionDenied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange: a project-level admin permission must not help at organization scope.
			f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, tt.roles)
			if tt.rolesErr != nil {
				f.srv = ai.NewConnectServer(ai.NewCredentialCore(f.store, f.keyring, testPolicy(), f.verify), f.checker,
					fakeRoles{err: tt.rolesErr}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			}
			req := createProjectReq(orgID)
			req.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION

			// Act
			_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, tt.principal, false)))

			// Assert
			if tt.want == 0 {
				require.NoError(t, err)
				return
			}
			requireCode(t, err, tt.want)
			require.Zero(t, f.store.writes)
			require.Empty(t, f.checker.calls, "organization scope must not consult project permissions")
		})
	}
}

func TestCreate_RejectsOperatorScopeAndBadInput(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	good := uuid.New().String()
	tests := []struct {
		name   string
		mutate func(*aiv1.CreateAiCredentialRequest)
	}{
		{"operator scope", func(r *aiv1.CreateAiCredentialRequest) { r.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR }},
		{"unspecified scope", func(r *aiv1.CreateAiCredentialRequest) {
			r.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_UNSPECIFIED
		}},
		{"scope id not a uuid", func(r *aiv1.CreateAiCredentialRequest) { r.ScopeId = "not-a-uuid" }},
		{"unspecified provider", func(r *aiv1.CreateAiCredentialRequest) { r.Provider = aiv1.AiProvider_AI_PROVIDER_UNSPECIFIED }},
		{"empty api key", func(r *aiv1.CreateAiCredentialRequest) { r.ApiKey = "" }},
		{"openai compatible without base url", func(r *aiv1.CreateAiCredentialRequest) {
			r.Provider = aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := createProjectReq(good)
			tt.mutate(req)

			_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "u1", false)))

			requireCode(t, err, connect.CodeInvalidArgument)
			require.Zero(t, f.store.writes)
		})
	}
}

func TestCreate_AnthropicAcceptsBaseURL(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	req := createProjectReq(uuid.New().String())
	req.Provider = aiv1.AiProvider_AI_PROVIDER_ANTHROPIC
	req.BaseUrl = "https://example.com/apps/anthropic"

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "u1", false)))

	require.NoError(t, err)
	require.Equal(t, 1, f.store.writes)
}

func TestCreate_SecondCredentialForScopeIsAlreadyExists(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	projectID := uuid.New().String()
	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))
	require.NoError(t, err)

	_, err = f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))

	requireCode(t, err, connect.CodeAlreadyExists)
}

func TestCreate_StoreFailureDoesNotLeakKey(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	f.store.createErr = errors.New("boom " + testAPIKey)

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(uuid.New().String()), "u1", false)))

	requireCode(t, err, connect.CodeInternal)
	require.NotContains(t, err.Error(), testAPIKey)
}

// seed creates a project credential through the service and returns its id.
func seed(t *testing.T, f *fixture, projectID string) string {
	t.Helper()
	resp, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))
	require.NoError(t, err)
	return resp.GetAiCredentialId()
}

func TestByID_RPCsRequireTheirPermission(t *testing.T) {
	projectID := uuid.New().String()
	tests := []struct {
		name string
		perm string
		call func(f *fixture, id string) error
	}{
		{"get needs read", ai.PermissionCredentialsRead, func(f *fixture, id string) error {
			_, err := f.srv.GetAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiCredentialRequest{AiCredentialId: id}, "u2", false)))
			return err
		}},
		{"update needs update", ai.PermissionCredentialsUpdate, func(f *fixture, id string) error {
			_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{FastModel: "f", SmartModel: "s"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "u2", false)))
			return err
		}},
		{"set enabled needs update", ai.PermissionCredentialsUpdate, func(f *fixture, id string) error {
			_, err := f.srv.SetAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: id}, "u2", false)))
			return err
		}},
		{"delete needs delete", ai.PermissionCredentialsDelete, func(f *fixture, id string) error {
			_, err := f.srv.DeleteAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: id}, "u2", false)))
			return err
		}},
		{"verify needs update", ai.PermissionCredentialsUpdate, func(f *fixture, id string) error {
			_, err := f.srv.VerifyAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.VerifyAiCredentialRequest{AiCredentialId: id}, "u2", false)))
			return err
		}},
		{"list needs read", ai.PermissionCredentialsRead, func(f *fixture, _ string) error {
			_, err := f.srv.ListAiCredentials(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.ListAiCredentialsRequest{
				Scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT, ScopeId: projectID}, "u2", false)))
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/denied", func(t *testing.T) {
			f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
			id := seed(t, f, projectID)
			f.checker.allow = map[string]bool{} // u2 holds nothing
			writes := f.store.writes

			err := tt.call(f, id)

			// A caller who may not read the credential is not told that the
			// id exists (ARCH-L03). List names its scope, not an id.
			want := connect.CodeNotFound
			if tt.name == "list needs read" {
				want = connect.CodePermissionDenied
			}
			requireCode(t, err, want)
			require.Equal(t, writes, f.store.writes)
			require.Len(t, f.store.rows, 1)
		})
		t.Run(tt.name+"/allowed", func(t *testing.T) {
			f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
			id := seed(t, f, projectID)
			f.checker.allow = map[string]bool{tt.perm: true}

			require.NoError(t, tt.call(f, id))
		})
	}
}

func TestByID_AReaderIsRefusedWithPermissionDenied(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String())
	f.checker.allow = map[string]bool{ai.PermissionCredentialsRead: true}

	_, err := f.srv.DeleteAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: id}, "u2", false)))

	requireCode(t, err, connect.CodePermissionDenied)
}

func TestUpdate_EmptyKeyKeepsStoredKeyAndNewKeyIsResealed(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	projectID := uuid.New().String()
	id := seed(t, f, projectID)
	before := f.store.rows[id].Secret

	_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{FastModel: "f2", SmartModel: "s2"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "u1", false)))
	require.NoError(t, err)
	require.Equal(t, before, f.store.rows[id].Secret)
	require.Equal(t, "f2", f.store.rows[id].FastModel)

	resp, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{ApiKey: "sk-new-key", FastModel: "f2", SmartModel: "s2"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"api_key", "fast_model", "smart_model"}}}), "u1", false)))
	require.NoError(t, err)
	require.NotContains(t, protojson.Format(resp), "sk-new-key")
	opened, err := f.keyring.Open(f.store.rows[id].Secret, airepo.CredentialSecretAAD(airepo.ScopeProject, projectID, id))
	require.NoError(t, err)
	require.Equal(t, "sk-new-key", string(opened))
}

func TestSetEnabled_TogglesAndListReturnsTheScopesCredential(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate, ai.PermissionCredentialsRead}, nil)
	projectID := uuid.New().String()
	id := seed(t, f, projectID)

	resp, err := f.srv.SetAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: id, Enabled: false}, "u1", false)))
	require.NoError(t, err)
	require.False(t, resp.GetEnabled())

	list, err := f.srv.ListAiCredentials(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.ListAiCredentialsRequest{
		Scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT, ScopeId: projectID}, "u1", false)))
	require.NoError(t, err)
	require.Len(t, list.GetCredentials(), 1)
	require.NotContains(t, protojson.Format(list), testAPIKey)
}

func TestTenantService_CannotReachOperatorCredential(t *testing.T) {
	// Arrange: the operator credential exists; the caller holds every tenant permission.
	f := newFixture(t, []string{ai.PermissionCredentialsRead, ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate, ai.PermissionCredentialsDelete}, nil)
	created, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey, FastModel: "f", SmartModel: "s"}, "op1", true)))
	require.NoError(t, err)
	id := created.GetAiCredentialId()

	// Act / Assert
	_, err = f.srv.GetAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiCredentialRequest{AiCredentialId: id}, "u1", false)))
	requireCode(t, err, connect.CodeNotFound)
	_, err = f.srv.DeleteAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: id}, "u1", false)))
	requireCode(t, err, connect.CodeNotFound)
	_, err = f.srv.ListAiCredentials(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.ListAiCredentialsRequest{
		Scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR}, "u1", false)))
	requireCode(t, err, connect.CodeInvalidArgument)
	require.Len(t, f.store.rows, 1)
}

func TestOperatorService_RequiresOperatorClaim(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsRead, ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate, ai.PermissionCredentialsDelete}, nil)
	create := &aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey, FastModel: "f", SmartModel: "s"}

	// A non-operator user, even holding every tenant permission, is refused on every RPC.
	_, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(create, "u1", false)))
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.op.GetOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetOperatorAiCredentialRequest{}, "u1", false)))
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.op.DeleteOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: "x"}, "u1", false)))
	requireCode(t, err, connect.CodePermissionDenied)
	require.Zero(t, f.store.writes)

	// An operator creates the single row, with no scope id and no key in the response.
	resp, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(create, "op1", true)))
	require.NoError(t, err)
	require.Equal(t, aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR, resp.GetScope())
	require.Empty(t, resp.GetScopeId())
	require.NotContains(t, protojson.Format(resp), testAPIKey)
	row := f.store.rows[resp.GetAiCredentialId()]
	_, err = f.keyring.Open(row.Secret, airepo.CredentialSecretAAD(airepo.ScopeOperator, "", row.ID))
	require.NoError(t, err)

	_, err = f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(create, "op1", true)))
	requireCode(t, err, connect.CodeAlreadyExists)

	got, err := f.op.GetOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetOperatorAiCredentialRequest{}, "op1", true)))
	require.NoError(t, err)
	require.Equal(t, resp.GetAiCredentialId(), got.GetAiCredentialId())
}

func TestOperatorService_UpdateSetEnabledDeleteOnlyTouchTheOperatorRow(t *testing.T) {
	// Arrange: one operator row and one project row.
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	projectCredID := seed(t, f, uuid.New().String())
	created, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, ApiKey: testAPIKey, FastModel: "f", SmartModel: "s"}, "op1", true)))
	require.NoError(t, err)
	opID := created.GetAiCredentialId()

	// Act / Assert: a project row is invisible to the operator RPCs.
	_, err = f.op.UpdateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: projectCredID, Resource: &aiv1.AiCredential{FastModel: "x", SmartModel: "y"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "op1", true)))
	requireCode(t, err, connect.CodeNotFound)
	_, err = f.op.DeleteOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: projectCredID}, "op1", true)))
	requireCode(t, err, connect.CodeNotFound)
	_, err = f.op.SetOperatorAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: projectCredID}, "op1", true)))
	requireCode(t, err, connect.CodeNotFound)

	// Non-operators are refused on the mutating RPCs too.
	_, err = f.op.UpdateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: opID, Resource: &aiv1.AiCredential{FastModel: "x", SmartModel: "y"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "u1", false)))
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.op.SetOperatorAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: opID}, "u1", false)))
	requireCode(t, err, connect.CodePermissionDenied)

	// The operator can update, disable and delete its own row.
	upd, err := f.op.UpdateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: opID, Resource: &aiv1.AiCredential{FastModel: "f2", SmartModel: "s2"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}), "op1", true)))
	require.NoError(t, err)
	require.Equal(t, "f2", upd.GetFastModel())
	off, err := f.op.SetOperatorAiCredentialEnabled(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.SetAiCredentialEnabledRequest{AiCredentialId: opID, Enabled: false}, "op1", true)))
	require.NoError(t, err)
	require.False(t, off.GetEnabled())
	_, err = f.op.DeleteOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: opID}, "op1", true)))
	require.NoError(t, err)
	require.Len(t, f.store.rows, 1)
}

func TestUpdate_ProviderCannotChangeAndBaseURLRulesFollowStoredProvider(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := seed(t, f, uuid.New().String()) // anthropic

	_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{BaseUrl: "https://example.com", FastModel: "f", SmartModel: "s"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"base_url", "fast_model", "smart_model"}}}), "u1", false)))

	requireCode(t, err, connect.CodeInvalidArgument)
}

func TestOrganizationCredential_ByIDRPCsRequireOwner(t *testing.T) {
	orgID := uuid.New().String()
	f := newFixture(t, nil, map[string]string{orgID + "/owner1": "owner", orgID + "/member1": "member"})
	req := createProjectReq(orgID)
	req.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(req, "owner1", false)))
	require.NoError(t, err)
	id := created.GetAiCredentialId()

	_, err = f.srv.GetAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiCredentialRequest{AiCredentialId: id}, "member1", false)))
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.srv.DeleteAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: id}, "member1", false)))
	requireCode(t, err, connect.CodePermissionDenied)

	_, err = f.srv.GetAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiCredentialRequest{AiCredentialId: id}, "stranger", false)))
	requireCode(t, err, connect.CodeNotFound)

	got, err := f.srv.GetAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiCredentialRequest{AiCredentialId: id}, "owner1", false)))
	require.NoError(t, err)
	require.Equal(t, aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION, got.GetScope())
	_, err = f.srv.DeleteAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.DeleteAiCredentialRequest{AiCredentialId: id}, "owner1", false)))
	require.NoError(t, err)
}

func openaiReq(scopeID, baseURL, apiKey string) *aiv1.CreateAiCredentialRequest {
	req := createProjectReq(scopeID)
	req.Provider = aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE
	req.BaseUrl = baseURL
	req.ApiKey = apiKey
	return req
}

func TestCreate_RejectsUnsafeEndpointsAndKeys(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	tests := []struct {
		name    string
		baseURL string
		apiKey  string
	}{
		{"http endpoint", "http://api.example.com/v1", testAPIKey},
		{"loopback endpoint", "https://127.0.0.1/v1", testAPIKey},
		{"metadata endpoint", "https://169.254.169.254/latest", testAPIKey},
		{"hostname resolving to a private address", "https://internal.example/v1", testAPIKey},
		{"api key over 4KiB", "https://api.example.com/v1", strings.Repeat("k", 4097)},
		{"api key of only whitespace", "https://api.example.com/v1", " \t\n "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(openaiReq(uuid.New().String(), tt.baseURL, tt.apiKey), "u1", false)))

			// Assert
			requireCode(t, err, connect.CodeInvalidArgument)
			require.Zero(t, f.store.writes)
			require.NotContains(t, err.Error(), testAPIKey)
		})
	}
}

func TestCreate_TrimsApiKeyBeforeSealing(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	scopeID := uuid.New().String()

	resp, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(openaiReq(scopeID, "https://api.example.com/v1", "  "+testAPIKey+"\n"), "u1", false)))

	require.NoError(t, err)
	row := f.store.rows[resp.GetAiCredentialId()]
	plain, err := f.keyring.Open(row.Secret, airepo.CredentialSecretAAD(row.Scope, row.ScopeID, row.ID))
	require.NoError(t, err)
	require.Equal(t, testAPIKey, string(plain))
}

func TestCreate_AcceptsApiKeyOfExactlyFourKiB(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(openaiReq(uuid.New().String(), "https://api.example.com/v1", strings.Repeat("k", 4096)), "u1", false)))

	require.NoError(t, err)
}

func TestUpdate_RejectsUnsafeEndpointAndOversizedKey(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	created, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(openaiReq(uuid.New().String(), "https://api.example.com/v1", testAPIKey), "u1", false)))
	require.NoError(t, err)
	id := created.GetAiCredentialId()
	writes := f.store.writes
	tests := []struct {
		name    string
		baseURL string
		apiKey  string
	}{
		{"private endpoint", "https://internal.example/v1", ""},
		{"http endpoint", "http://api.example.com/v1", ""},
		{"api key over 4KiB", "https://api.example.com/v1", strings.Repeat("k", 4097)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(f.current(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{BaseUrl: tt.baseURL, ApiKey: tt.apiKey, FastModel: "f", SmartModel: "s"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"base_url", "api_key", "fast_model", "smart_model"}}}), "u1", false)))

			requireCode(t, err, connect.CodeInvalidArgument)
			require.Equal(t, "https://api.example.com/v1", f.store.rows[id].BaseURL)
			require.Equal(t, writes, f.store.writes)
		})
	}
}

func TestOperatorCreate_RejectsUnsafeEndpoint(t *testing.T) {
	f := newFixture(t, nil, nil)

	_, err := f.op.CreateOperatorAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.CreateOperatorAiCredentialRequest{
		Provider: aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE, BaseUrl: "https://10.0.0.1/v1",
		ApiKey: testAPIKey, FastModel: "f", SmartModel: "s"}, "op1", true)))

	requireCode(t, err, connect.CodeInvalidArgument)
	require.Zero(t, f.store.writes)
}

// current gives req the etag of the stored credential, as a caller that has
// just read it, unless it already carries one.
func (f *fixture) current(req *aiv1.UpdateAiCredentialRequest) *aiv1.UpdateAiCredentialRequest {
	if r := req.GetResource(); r != nil && r.Etag == "" {
		if row, ok := f.store.rows[req.GetAiCredentialId()]; ok {
			r.Etag = ai.CredentialETag(row)
		}
	}
	return req
}

func TestUpdateAiCredential_RefusesAMissingOrStaleEtag(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate}, nil)
	id := "11111111-1111-1111-1111-111111111111"
	f.store.rows[id] = airepo.Credential{ID: id, Scope: airepo.ScopeProject, ScopeID: "22222222-2222-2222-2222-222222222222", Provider: airepo.ProviderAnthropic, FastModel: "f", SmartModel: "s"}
	stale := ai.CredentialETag(airepo.Credential{FastModel: "older"})

	for tag, code := range map[string]connect.Code{"": connect.CodeInvalidArgument, stale: connect.CodeAborted} {
		_, err := f.srv.UpdateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.UpdateAiCredentialRequest{AiCredentialId: id, Resource: &aiv1.AiCredential{FastModel: "f2", SmartModel: "s2", Etag: tag}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"fast_model", "smart_model"}}}, "u1", false)))

		require.Equal(t, code, connect.CodeOf(err), "etag %q: %v", tag, err)
		require.Equal(t, "f", f.store.rows[id].FastModel)
	}
}
