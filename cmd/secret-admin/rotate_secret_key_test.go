package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/secretbox"
)

type fakeRewrapStore struct {
	rows  []secretrepo.RewrapRow
	pages int
}

func (f *fakeRewrapStore) ListForRewrap(_ context.Context, active, afterID string, afterVersion int32, limit int) ([]secretrepo.RewrapRow, error) {
	f.pages++
	var out []secretrepo.RewrapRow
	for _, r := range f.rows {
		after := r.SecretID > afterID || (r.SecretID == afterID && r.Number > afterVersion)
		if r.Sealed.KeyID != active && after && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeRewrapStore) RewrapVersion(_ context.Context, secretID string, version int32, _, next secretbox.Sealed) (bool, error) {
	i := slices.IndexFunc(f.rows, func(r secretrepo.RewrapRow) bool { return r.SecretID == secretID && r.Number == version })
	f.rows[i].Sealed = next
	return true, nil
}

func ring(t *testing.T, active string) *secretbox.Keyring {
	t.Helper()
	k, err := secretbox.NewKeyring(active, map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32), "k2": bytes.Repeat([]byte{2}, 32)})
	require.NoError(t, err)
	return k
}

func sealedRows(t *testing.T, n int) []secretrepo.RewrapRow {
	t.Helper()
	rows := make([]secretrepo.RewrapRow, n)
	for i := range rows {
		v := int32(i + 1)
		sealed, err := ring(t, "k1").Seal([]byte("value"), secretrepo.VersionAAD("p", "sec-a", v))
		require.NoError(t, err)
		rows[i] = secretrepo.RewrapRow{ProjectID: "p", SecretID: "sec-a", Number: v, Sealed: sealed}
	}
	return rows
}

func keySpec(t *testing.T) string {
	t.Helper()
	t.Setenv("K1", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	t.Setenv("K2", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)))
	return "k2=env:K2,k1=env:K1"
}

func TestRotateSecretKeyWalksEveryBatch(t *testing.T) {
	store := &fakeRewrapStore{rows: sealedRows(t, rewrapBatch+3)}
	var out bytes.Buffer

	err := rotateSecretKey(context.Background(), store, keySpec(t), &out)

	require.NoError(t, err)
	require.Equal(t, "active_key=k2 rewrapped=203 already_current=0 skipped=0\n", out.String())
	require.GreaterOrEqual(t, store.pages, 2)
	for _, r := range store.rows {
		plain, err := ring(t, "k2").Open(r.Sealed, secretrepo.VersionAAD(r.ProjectID, r.SecretID, r.Number))
		require.NoError(t, err)
		require.Equal(t, "value", string(plain))
	}
}

func TestRotateSecretKeyReportsUnreadableRowsAndContinues(t *testing.T) {
	store := &fakeRewrapStore{rows: sealedRows(t, rewrapBatch+3)}
	store.rows[0].ProjectID = "other" // wrong AAD
	var out bytes.Buffer

	err := rotateSecretKey(context.Background(), store, keySpec(t), &out)

	require.ErrorContains(t, err, "sec-a/1")
	require.NotContains(t, err.Error()+out.String(), "value")
	require.Contains(t, out.String(), "rewrapped=202")
}
