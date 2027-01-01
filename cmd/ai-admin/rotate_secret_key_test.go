package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
)

type fakeRewrapStore struct {
	rows    []airepo.Credential
	swapped map[string]secretbox.Sealed
	listErr error
}

func (f *fakeRewrapStore) List(context.Context) ([]airepo.Credential, error) {
	return f.rows, f.listErr
}

func (f *fakeRewrapStore) RewrapSecret(_ context.Context, id string, _, next secretbox.Sealed) (bool, error) {
	if f.swapped == nil {
		f.swapped = map[string]secretbox.Sealed{}
	}
	f.swapped[id] = next
	return true, nil
}

func keyB64(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func TestRotateSecretKey_MovesKeysToTheFirstKeyUnderTheRowAAD(t *testing.T) {
	// Arrange
	ctx := context.Background()
	t.Setenv("OLD_AI_KEY", keyB64(1))
	t.Setenv("NEW_AI_KEY", keyB64(2))
	oldRing, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), "k1=env:OLD_AI_KEY")
	require.NoError(t, err)
	sealed, err := oldRing.Seal([]byte("sk-secret"), airepo.CredentialSecretAAD(airepo.ScopeProject, "p1", "c1"))
	require.NoError(t, err)
	store := &fakeRewrapStore{rows: []airepo.Credential{{ID: "c1", Scope: airepo.ScopeProject, ScopeID: "p1", Secret: sealed}}}
	var out bytes.Buffer

	// Act
	err = rotateSecretKey(ctx, store, "k2=env:NEW_AI_KEY,k1=env:OLD_AI_KEY", &out)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "k2", store.swapped["c1"].KeyID)
	require.Contains(t, out.String(), "active_key=k2")
	require.Contains(t, out.String(), "rewrapped=1")
	require.NotContains(t, out.String(), "sk-secret")
}

func TestRotateSecretKey_ReportsRowsItCannotOpen(t *testing.T) {
	// Arrange: sealed under the wrong AAD (a row moved to another scope).
	ctx := context.Background()
	t.Setenv("OLD_AI_KEY", keyB64(1))
	t.Setenv("NEW_AI_KEY", keyB64(2))
	oldRing, _ := secretbox.LoadKeyring(ctx, secretref.NewResolver(), "k1=env:OLD_AI_KEY")
	sealed, _ := oldRing.Seal([]byte("x"), airepo.CredentialSecretAAD(airepo.ScopeProject, "other", "c1"))
	store := &fakeRewrapStore{rows: []airepo.Credential{{ID: "c1", Scope: airepo.ScopeProject, ScopeID: "p1", Secret: sealed}}}

	// Act
	err := rotateSecretKey(ctx, store, "k2=env:NEW_AI_KEY,k1=env:OLD_AI_KEY", &bytes.Buffer{})

	// Assert
	require.Error(t, err)
	require.Empty(t, store.swapped)
}

func TestRotateSecretKey_FailsOnListErrorOrBadKeySpec(t *testing.T) {
	t.Setenv("NEW_AI_KEY", keyB64(2))
	require.Error(t, rotateSecretKey(context.Background(), &fakeRewrapStore{listErr: errors.New("db")}, "k2=env:NEW_AI_KEY", &bytes.Buffer{}))
	require.Error(t, rotateSecretKey(context.Background(), &fakeRewrapStore{}, "", &bytes.Buffer{}))
}
