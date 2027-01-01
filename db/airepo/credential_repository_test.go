package airepo_test

import (
	"bytes"
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/ai/dbtest"
	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

func newKeyring(t *testing.T, activeID string) *secretbox.Keyring {
	t.Helper()
	keys := map[string][]byte{
		"k1": bytes.Repeat([]byte{1}, secretbox.KeySize),
		"k2": bytes.Repeat([]byte{2}, secretbox.KeySize),
	}
	kr, err := secretbox.NewKeyring(activeID, keys)
	require.NoError(t, err)
	return kr
}

// newCredential seals a dummy API key under the AAD of the row it is stored in.
func newCredential(t *testing.T, kr *secretbox.Keyring, scope, scopeID, provider, baseURL string) airepo.NewCredential {
	t.Helper()
	id := uuid.New().String()
	sealed, err := kr.Seal([]byte("sk-test-dummy"), airepo.CredentialSecretAAD(scope, scopeID, id))
	require.NoError(t, err)
	return airepo.NewCredential{
		ID: id, Scope: scope, ScopeID: scopeID, Provider: provider, BaseURL: baseURL,
		Secret: sealed, FastModel: "fast", SmartModel: "smart", CreatedBy: "user-1",
	}
}

func TestCredentialRepository_CreateStoresSealedSecretReadableOnlyWithItsOwnAAD(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	org := uuid.New().String()
	in := newCredential(t, kr, airepo.ScopeOrganization, org, airepo.ProviderAnthropic, "")

	created, err := r.Create(ctx, in)
	require.NoError(t, err)
	got, err := r.Get(ctx, created.ID)

	require.NoError(t, err)
	require.True(t, got.Enabled)
	require.Equal(t, org, got.ScopeID)
	plain, err := kr.Open(got.Secret, airepo.CredentialSecretAAD(got.Scope, got.ScopeID, got.ID))
	require.NoError(t, err)
	require.Equal(t, "sk-test-dummy", string(plain))
	_, err = kr.Open(got.Secret, airepo.CredentialSecretAAD(got.Scope, got.ScopeID, uuid.New().String()))
	require.ErrorIs(t, err, secretbox.ErrDecrypt)
	_, err = kr.Open(got.Secret, airepo.CredentialSecretAAD(airepo.ScopeOrganization, uuid.New().String(), got.ID))
	require.ErrorIs(t, err, secretbox.ErrDecrypt)
}

func TestCredentialRepository_OneRowPerScope(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	org := uuid.New().String()
	_, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeOrganization, org, airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	_, err = r.Create(ctx, newCredential(t, kr, airepo.ScopeOperator, "", airepo.ProviderAnthropic, ""))
	require.NoError(t, err)

	_, errOrg := r.Create(ctx, newCredential(t, kr, airepo.ScopeOrganization, org, airepo.ProviderAnthropic, ""))
	_, errOp := r.Create(ctx, newCredential(t, kr, airepo.ScopeOperator, "", airepo.ProviderAnthropic, ""))
	_, errOtherOrg := r.Create(ctx, newCredential(t, kr, airepo.ScopeOrganization, uuid.New().String(), airepo.ProviderAnthropic, ""))
	_, errSameIDProject := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, org, airepo.ProviderAnthropic, ""))

	require.ErrorIs(t, errOrg, airepo.ErrScopeTaken)
	require.ErrorIs(t, errOp, airepo.ErrScopeTaken)
	require.NoError(t, errOtherOrg)
	require.NoError(t, errSameIDProject, "scope is part of the uniqueness key")
}

func TestCredentialRepository_CreateRejectsConstraintViolations(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	id := uuid.New().String()
	tests := []struct {
		name string
		in   airepo.NewCredential
	}{
		{"operator with a scope id", newCredential(t, kr, airepo.ScopeOperator, id, airepo.ProviderAnthropic, "")},
		{"organization without a scope id", newCredential(t, kr, airepo.ScopeOrganization, "", airepo.ProviderAnthropic, "")},
		{"openai_compatible without base_url", newCredential(t, kr, airepo.ScopeProject, id, airepo.ProviderOpenAICompatible, "")},
		{"unknown provider", newCredential(t, kr, airepo.ScopeProject, id, "gemini", "")},
		{"unknown scope", newCredential(t, kr, "global", id, airepo.ProviderAnthropic, "")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.Create(ctx, tc.in)

			require.ErrorIs(t, err, airepo.ErrInvalid)
			_, getErr := r.Get(ctx, tc.in.ID)
			require.ErrorIs(t, getErr, airepo.ErrNotFound, "a rejected row must not be stored")
		})
	}
}

func TestCredentialRepository_AnthropicAcceptsOptionalBaseURL(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	for _, baseURL := range []string{"", "https://dashscope-intl.aliyuncs.com/apps/anthropic"} {
		t.Run("base_url="+baseURL, func(t *testing.T) {
			in := newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, baseURL)

			_, err := r.Create(ctx, in)

			require.NoError(t, err)
			got, err := r.Get(ctx, in.ID)
			require.NoError(t, err)
			require.Equal(t, baseURL, got.BaseURL)
		})
	}
}

func TestCredentialRepository_GetByScope(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	org := uuid.New().String()
	op, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeOperator, "", airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	orgCred, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeOrganization, org, airepo.ProviderOpenAICompatible, "https://llm.example.com/v1"))
	require.NoError(t, err)

	gotOp, errOp := r.GetByScope(ctx, airepo.ScopeOperator, "")
	gotOrg, errOrg := r.GetByScope(ctx, airepo.ScopeOrganization, org)
	_, errMissing := r.GetByScope(ctx, airepo.ScopeProject, org)

	require.NoError(t, errOp)
	require.Equal(t, op.ID, gotOp.ID)
	require.NoError(t, errOrg)
	require.Equal(t, orgCred.ID, gotOrg.ID)
	require.Equal(t, "https://llm.example.com/v1", gotOrg.BaseURL)
	require.ErrorIs(t, errMissing, airepo.ErrNotFound)
}

func TestCredentialRepository_UpdateKeepsSecretWhenNoneGiven(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	created, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderOpenAICompatible, "https://a.example.com"))
	require.NoError(t, err)

	got, err := updateCurrent(ctx, r, created.ID, airepo.UpdateCredential{BaseURL: "https://b.example.com", FastModel: "f2", SmartModel: "s2"})

	require.NoError(t, err)
	require.Equal(t, "https://b.example.com", got.BaseURL)
	require.Equal(t, "f2", got.FastModel)
	require.Equal(t, "s2", got.SmartModel)
	require.Equal(t, created.Secret, got.Secret)
}

func TestCredentialRepository_UpdateReplacesSecretWhenGiven(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	created, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	next, err := kr.Seal([]byte("sk-test-new"), airepo.CredentialSecretAAD(created.Scope, created.ScopeID, created.ID))
	require.NoError(t, err)

	got, err := updateCurrent(ctx, r, created.ID, airepo.UpdateCredential{FastModel: "f", SmartModel: "s", Secret: &next})

	require.NoError(t, err)
	plain, err := kr.Open(got.Secret, airepo.CredentialSecretAAD(got.Scope, got.ScopeID, got.ID))
	require.NoError(t, err)
	require.Equal(t, "sk-test-new", string(plain))
}

func TestCredentialRepository_UpdateRejectsViolationAndMissing(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	created, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderOpenAICompatible, "https://a.example.com"))
	require.NoError(t, err)

	_, errInvalid := updateCurrent(ctx, r, created.ID, airepo.UpdateCredential{BaseURL: "", FastModel: "f", SmartModel: "s"})
	_, errMissing := updateCurrent(ctx, r, uuid.New().String(), airepo.UpdateCredential{BaseURL: "https://x.example.com", FastModel: "f", SmartModel: "s"})

	require.ErrorIs(t, errInvalid, airepo.ErrInvalid)
	require.ErrorIs(t, errMissing, airepo.ErrNotFound)
}

func TestCredentialRepository_SetEnabled(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	created, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)

	off, err := r.SetEnabled(ctx, created.ID, false)
	require.NoError(t, err)
	on, err := r.SetEnabled(ctx, created.ID, true)
	require.NoError(t, err)
	_, errMissing := r.SetEnabled(ctx, uuid.New().String(), true)

	require.False(t, off.Enabled)
	require.True(t, on.Enabled)
	require.ErrorIs(t, errMissing, airepo.ErrNotFound)
}

func TestCredentialRepository_RecordVerification(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	created, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	require.Nil(t, created.LastVerifiedAt)
	at := time.Now().UTC().Truncate(time.Microsecond)

	failed, err := r.RecordVerification(ctx, created.ID, nil, "401 unauthorized")
	require.NoError(t, err)
	ok, err := r.RecordVerification(ctx, created.ID, &at, "")
	require.NoError(t, err)
	failedAgain, err := r.RecordVerification(ctx, created.ID, nil, "timeout")
	require.NoError(t, err)

	require.Nil(t, failed.LastVerifiedAt)
	require.Equal(t, "401 unauthorized", failed.LastError)
	require.NotNil(t, ok.LastVerifiedAt)
	require.True(t, at.Equal(*ok.LastVerifiedAt))
	require.Empty(t, ok.LastError)
	require.NotNil(t, failedAgain.LastVerifiedAt, "a failure keeps the last success time")
	require.Equal(t, "timeout", failedAgain.LastError)
}

func TestCredentialRepository_DeleteCascadesUsageAndKeepsRuns(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	pool := dbtest.NewPostgres(t)
	r := airepo.NewCredentialRepository(pool)
	created, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO ai_usage_daily (credential_id, project_id, usage_date, feature, requests)
		VALUES ($1, $2, CURRENT_DATE, 'analyze_failure', 1)`, created.ID, uuid.New().String())
	require.NoError(t, err)
	runID := uuid.New().String()
	_, err = pool.Exec(ctx, `INSERT INTO ai_runs (id, project_id, feature, on_behalf_of, credential_id)
		VALUES ($1, $2, 'analyze_failure', 'user-1', $3)`, runID, uuid.New().String(), created.ID)
	require.NoError(t, err)

	require.NoError(t, r.Delete(ctx, created.ID))

	_, getErr := r.Get(ctx, created.ID)
	require.ErrorIs(t, getErr, airepo.ErrNotFound)
	require.ErrorIs(t, r.Delete(ctx, created.ID), airepo.ErrNotFound)
	var usage int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM ai_usage_daily`).Scan(&usage))
	require.Zero(t, usage)
	var credID *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT credential_id::text FROM ai_runs WHERE id = $1`, runID).Scan(&credID))
	require.Nil(t, credID, "the run record outlives its credential")
}

func TestSchema_RunAndUsageConstraints(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	_, errStatus := pool.Exec(ctx, `INSERT INTO ai_runs (id, project_id, feature, on_behalf_of, status)
		VALUES ($1, $2, 'f', 'u', 'exploded')`, uuid.New().String(), uuid.New().String())
	_, errUsage := pool.Exec(ctx, `INSERT INTO ai_usage_daily (credential_id, project_id, usage_date, feature)
		VALUES ($1, $2, CURRENT_DATE, 'f')`, uuid.New().String(), uuid.New().String())

	require.Error(t, errStatus)
	require.Error(t, errUsage, "usage must reference an existing credential")
}

func TestCredentialRepository_RewrapSecretIsCompareAndSwap(t *testing.T) {
	ctx := context.Background()
	krOld := newKeyring(t, "k1")
	krNew := newKeyring(t, "k2")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	created, err := r.Create(ctx, newCredential(t, krOld, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	aad := airepo.CredentialSecretAAD(created.Scope, created.ScopeID, created.ID)
	plain, err := krNew.Open(created.Secret, aad)
	require.NoError(t, err)
	next, err := krNew.Seal(plain, aad)
	require.NoError(t, err)

	swapped, err := r.RewrapSecret(ctx, created.ID, created.Secret, next)
	require.NoError(t, err)
	stale, err := r.RewrapSecret(ctx, created.ID, created.Secret, next)
	require.NoError(t, err)

	require.True(t, swapped)
	require.False(t, stale, "the row no longer holds the old ciphertext")
	got, err := r.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, "k2", got.Secret.KeyID)
}

func TestCredentialRepository_ListAllForRewrap(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	a, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeOperator, "", airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	b, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)

	got, err := r.List(ctx)

	require.NoError(t, err)
	require.Len(t, got, 2)
	require.ElementsMatch(t, []string{a.ID, b.ID}, []string{got[0].ID, got[1].ID})
}

// updateCurrent applies in over whatever the row currently holds.
func updateCurrent(ctx context.Context, r *airepo.CredentialRepository, id string, in airepo.UpdateCredential) (airepo.Credential, error) {
	current, err := r.Get(ctx, id)
	if err != nil {
		return airepo.Credential{}, err
	}
	return r.Update(ctx, id, in, current)
}

// The values the caller's etag was checked against are part of the write.
func TestCredentialRepository_UpdateRefusesAChangedRow(t *testing.T) {
	ctx := context.Background()
	kr := newKeyring(t, "k1")
	r := airepo.NewCredentialRepository(dbtest.NewPostgres(t))
	read, err := r.Create(ctx, newCredential(t, kr, airepo.ScopeProject, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	_, err = r.Update(ctx, read.ID, airepo.UpdateCredential{FastModel: "f2", SmartModel: "s2"}, read)
	require.NoError(t, err)

	_, err = r.Update(ctx, read.ID, airepo.UpdateCredential{FastModel: "f3", SmartModel: "s3"}, read)

	require.ErrorIs(t, err, etag.ErrMismatch)
}
