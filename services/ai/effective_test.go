package ai_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/lon9/minerva/db/airepo"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai"
)

// fakeProjects maps project id to organization id and counts lookups.
type fakeProjects struct {
	orgs  map[string]string
	err   error
	calls int
}

func (f *fakeProjects) ProjectOrganization(_ context.Context, projectID string) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	return f.orgs[projectID], nil
}

type effectiveFixture struct {
	*fixture
	projects *fakeProjects
	project  string
	org      string
}

func newEffectiveFixture(t *testing.T, allow []string) *effectiveFixture {
	t.Helper()
	f := newFixture(t, allow, nil)
	e := &effectiveFixture{fixture: f, project: uuid.New().String(), org: uuid.New().String()}
	e.projects = &fakeProjects{orgs: map[string]string{e.project: e.org}}
	core := ai.NewCredentialCore(f.store, f.keyring, testPolicy(), f.verify)
	f.srv = ai.NewConnectServer(core, f.checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithProjectOrganizations(e.projects))
	return e
}

// put stores a credential row directly, bypassing the RPCs.
func (e *effectiveFixture) put(t *testing.T, scope, scopeID string, enabled bool, fast string) {
	t.Helper()
	id := uuid.New().String()
	e.store.rows[id] = airepo.Credential{
		ID: id, Scope: scope, ScopeID: scopeID, Provider: airepo.ProviderAnthropic,
		FastModel: fast, SmartModel: "smart-" + fast, Enabled: enabled,
	}
}

func (e *effectiveFixture) get(t testing.TB, projectID string) (*aiv1.GetEffectiveAiCredentialResponse, error) {
	resp, err := e.srv.GetEffectiveAiCredential(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetEffectiveAiCredentialRequest{ProjectId: projectID}, "u1", false)))
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func TestGetEffective_DeniedWithoutUsePermission(t *testing.T) {
	// Arrange
	e := newEffectiveFixture(t, []string{ai.PermissionCredentialsRead, ai.PermissionUsageRead})
	e.put(t, airepo.ScopeOrganization, e.org, true, "org")

	// Act
	_, err := e.get(t, e.project)

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Zero(t, e.projects.calls, "an unauthorized caller must not trigger a project lookup")
}

func TestGetEffective_DeniedWhenPermissionCheckFails(t *testing.T) {
	e := newEffectiveFixture(t, []string{ai.PermissionUse})
	e.checker.err = errors.New("iam down")

	_, err := e.get(t, e.project)

	requireCode(t, err, connect.CodePermissionDenied)
}

func TestGetEffective_RejectsMalformedProjectID(t *testing.T) {
	e := newEffectiveFixture(t, []string{ai.PermissionUse})

	_, err := e.get(t, "not-a-uuid")

	requireCode(t, err, connect.CodeInvalidArgument)
}

func TestGetEffective_Resolution(t *testing.T) {
	tests := []struct {
		name      string
		rows      func(t *testing.T, e *effectiveFixture)
		available bool
		scope     aiv1.AiCredentialScope
		fast      string
	}{
		{
			name:      "uses the organization credential when the project has none",
			rows:      func(t *testing.T, e *effectiveFixture) { e.put(t, airepo.ScopeOrganization, e.org, true, "org") },
			available: true, scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION, fast: "org",
		},
		{
			name: "prefers an enabled project credential over the organization's",
			rows: func(t *testing.T, e *effectiveFixture) {
				e.put(t, airepo.ScopeOrganization, e.org, true, "org")
				e.put(t, airepo.ScopeProject, e.project, true, "proj")
			},
			available: true, scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT, fast: "proj",
		},
		{
			name: "falls back to the organization when the project credential is disabled",
			rows: func(t *testing.T, e *effectiveFixture) {
				e.put(t, airepo.ScopeOrganization, e.org, true, "org")
				e.put(t, airepo.ScopeProject, e.project, false, "proj")
			},
			available: true, scope: aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION, fast: "org",
		},
		{
			name:      "is unavailable when only a disabled organization credential exists",
			rows:      func(t *testing.T, e *effectiveFixture) { e.put(t, airepo.ScopeOrganization, e.org, false, "org") },
			available: false,
		},
		{
			name:      "never uses the operator credential",
			rows:      func(t *testing.T, e *effectiveFixture) { e.put(t, airepo.ScopeOperator, "", true, "op") },
			available: false,
		},
		{
			name: "ignores another organization's credential",
			rows: func(t *testing.T, e *effectiveFixture) {
				e.put(t, airepo.ScopeOrganization, uuid.New().String(), true, "other")
			},
			available: false,
		},
		{
			name:      "is unavailable when nothing is registered",
			rows:      func(*testing.T, *effectiveFixture) {},
			available: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			e := newEffectiveFixture(t, []string{ai.PermissionUse})
			tt.rows(t, e)

			// Act
			got, err := e.get(t, e.project)

			// Assert
			require.NoError(t, err)
			require.Equal(t, tt.available, got.GetAvailable())
			if !tt.available {
				require.Equal(t, aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_UNSPECIFIED, got.GetSourceScope())
				require.Empty(t, got.GetFastModel())
				return
			}
			require.Equal(t, tt.scope, got.GetSourceScope())
			require.Equal(t, aiv1.AiProvider_AI_PROVIDER_ANTHROPIC, got.GetProvider())
			require.Equal(t, tt.fast, got.GetFastModel())
			require.Equal(t, "smart-"+tt.fast, got.GetSmartModel())
		})
	}
}

func TestGetEffective_NeverReturnsKeyMaterial(t *testing.T) {
	e := newEffectiveFixture(t, []string{ai.PermissionUse, ai.PermissionCredentialsCreate, ai.PermissionCredentialsUpdate})
	_, err := e.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(e.project), "u1", false)))
	require.NoError(t, err)

	got, err := e.get(t, e.project)

	require.NoError(t, err)
	require.True(t, got.GetAvailable())
	b, err := protojson.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(b), testAPIKey)
}

func TestGetEffective_UnknownProjectIsNotFound(t *testing.T) {
	e := newEffectiveFixture(t, []string{ai.PermissionUse})
	e.put(t, airepo.ScopeOrganization, e.org, true, "org")

	_, err := e.get(t, uuid.New().String())

	requireCode(t, err, connect.CodeNotFound)
}

func TestGetEffective_ProjectLookupFailureFailsClosed(t *testing.T) {
	e := newEffectiveFixture(t, []string{ai.PermissionUse})
	e.put(t, airepo.ScopeOrganization, e.org, true, "org")
	e.projects.err = errors.New("project service: secret detail")

	_, err := e.get(t, e.project)

	requireCode(t, err, connect.CodeUnavailable)
	require.NotContains(t, err.Error(), "secret detail")
}

func TestGetEffective_ProjectCredentialDoesNotNeedAProjectLookup(t *testing.T) {
	e := newEffectiveFixture(t, []string{ai.PermissionUse})
	e.put(t, airepo.ScopeProject, e.project, true, "proj")

	got, err := e.get(t, e.project)

	require.NoError(t, err)
	require.Equal(t, "proj", got.GetFastModel())
	require.Zero(t, e.projects.calls)
}

func TestCachedProjectOrganizations(t *testing.T) {
	t.Run("serves repeated lookups from the cache", func(t *testing.T) {
		inner := &fakeProjects{orgs: map[string]string{"p": "o"}}
		c := ai.NewCachedProjectOrganizations(inner, time.Minute)

		for range 3 {
			got, err := c.ProjectOrganization(context.Background(), "p")
			require.NoError(t, err)
			require.Equal(t, "o", got)
		}

		require.Equal(t, 1, inner.calls)
	})
	t.Run("does not cache unknown projects or errors", func(t *testing.T) {
		inner := &fakeProjects{orgs: map[string]string{}}
		c := ai.NewCachedProjectOrganizations(inner, time.Minute)

		_, _ = c.ProjectOrganization(context.Background(), "p")
		inner.orgs["p"] = "o"
		got, err := c.ProjectOrganization(context.Background(), "p")

		require.NoError(t, err)
		require.Equal(t, "o", got)
		require.Equal(t, 2, inner.calls)
	})
	t.Run("refetches after the TTL", func(t *testing.T) {
		inner := &fakeProjects{orgs: map[string]string{"p": "o"}}
		c := ai.NewCachedProjectOrganizations(inner, time.Nanosecond)

		_, _ = c.ProjectOrganization(context.Background(), "p")
		time.Sleep(2 * time.Millisecond)
		_, _ = c.ProjectOrganization(context.Background(), "p")

		require.Equal(t, 2, inner.calls)
	})
}
