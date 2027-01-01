package admin

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
)

// RewrapSecret is the compare-and-swap the real repository performs: it only
// writes when the row still holds the secret the caller read.
func (s *fakeIdentityProviderStore) RewrapSecret(_ context.Context, id string, old, next repo.SealedSecret) (bool, error) {
	cur, ok := s.rows[id]
	if !ok || cur.Source != repo.IdentityProviderSourceAPI {
		return false, nil
	}
	if cur.SecretKeyID != old.KeyID || !bytes.Equal(cur.SecretNonce, old.Nonce) {
		return false, nil
	}
	cur.SecretCiphertext, cur.SecretNonce, cur.SecretKeyID = next.Ciphertext, next.Nonce, next.KeyID
	s.rows[id] = cur
	return true, nil
}

func rotationKeyrings(t *testing.T) (oldOnly, rotated *secretbox.Keyring) {
	t.Helper()
	k1, k2 := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	oldOnly, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": k1})
	if err != nil {
		t.Fatal(err)
	}
	rotated, err = secretbox.NewKeyring("k2", map[string][]byte{"k2": k2, "k1": k1})
	if err != nil {
		t.Fatal(err)
	}
	return oldOnly, rotated
}

func sealedRow(t *testing.T, id string, keys *secretbox.Keyring, secret string) repo.IdentityProvider {
	t.Helper()
	sealed, err := keys.Seal([]byte(secret), repo.IdentityProviderSecretAAD(id))
	if err != nil {
		t.Fatal(err)
	}
	row := apiRow(id, true)
	row.SecretCiphertext, row.SecretNonce, row.SecretKeyID = sealed.Ciphertext, sealed.Nonce, sealed.KeyID
	return row
}

func openRow(t *testing.T, keys *secretbox.Keyring, row repo.IdentityProvider) string {
	t.Helper()
	pt, err := keys.Open(secretbox.Sealed{Ciphertext: row.SecretCiphertext, Nonce: row.SecretNonce, KeyID: row.SecretKeyID}, repo.IdentityProviderSecretAAD(row.ID))
	if err != nil {
		t.Fatalf("open %s: %v", row.ID, err)
	}
	return string(pt)
}

func TestReencryptIdentityProviderSecrets_MovesRowsToTheActiveKey(t *testing.T) {
	oldKeys, rotated := rotationKeyrings(t)
	store := newFakeIdentityProviderStore(sealedRow(t, "a", oldKeys, "secret-a"), sealedRow(t, "b", oldKeys, "secret-b"))

	res, err := ReencryptIdentityProviderSecrets(context.Background(), store, rotated)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Rewrapped != 2 || res.AlreadyCurrent != 0 || res.Skipped != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	for id, want := range map[string]string{"a": "secret-a", "b": "secret-b"} {
		row := store.rows[id]
		if row.SecretKeyID != "k2" {
			t.Errorf("%s: key id = %q, want k2", id, row.SecretKeyID)
		}
		if got := openRow(t, rotated, row); got != want {
			t.Errorf("%s: plaintext changed: %q", id, got)
		}
	}
}

func TestReencryptIdentityProviderSecrets_IsIdempotentAndIgnoresConfigRows(t *testing.T) {
	oldKeys, rotated := rotationKeyrings(t)
	store := newFakeIdentityProviderStore(sealedRow(t, "a", oldKeys, "secret-a"), configRow("google", true))
	if _, err := ReencryptIdentityProviderSecrets(context.Background(), store, rotated); err != nil {
		t.Fatal(err)
	}

	res, err := ReencryptIdentityProviderSecrets(context.Background(), store, rotated)

	if err != nil {
		t.Fatal(err)
	}
	if res.Rewrapped != 0 || res.AlreadyCurrent != 1 {
		t.Fatalf("second run should be a no-op: %+v", res)
	}
	if store.rows["google"].SecretRef != "env:S" || store.rows["google"].SecretCiphertext != nil {
		t.Fatalf("config row touched: %+v", store.rows["google"])
	}
}

func TestReencryptIdentityProviderSecrets_ReportsRowsItCannotOpenButKeepsGoing(t *testing.T) {
	oldKeys, rotated := rotationKeyrings(t)
	lost, err := secretbox.NewKeyring("k0", map[string][]byte{"k0": bytes.Repeat([]byte{9}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	store := newFakeIdentityProviderStore(sealedRow(t, "good", oldKeys, "ok"), sealedRow(t, "bad", lost, "x"))

	res, err := ReencryptIdentityProviderSecrets(context.Background(), store, rotated)

	if err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("want an error naming the failed provider, got %v", err)
	}
	if !errors.Is(err, secretbox.ErrUnknownKey) {
		t.Errorf("error should wrap the cause: %v", err)
	}
	if res.Rewrapped != 1 || store.rows["good"].SecretKeyID != "k2" {
		t.Fatalf("healthy rows must still be rewrapped: %+v", res)
	}
	if store.rows["bad"].SecretKeyID != "k0" {
		t.Fatal("the unreadable row must be left untouched")
	}
}

func TestReencryptIdentityProviderSecrets_SkipsRowsChangedConcurrently(t *testing.T) {
	oldKeys, rotated := rotationKeyrings(t)
	inner := newFakeIdentityProviderStore(sealedRow(t, "a", oldKeys, "old-secret"))
	store := &racingStore{fakeIdentityProviderStore: inner, onList: func() {
		// An Operator replaces the secret between our List and our write.
		row := inner.rows["a"]
		fresh, _ := oldKeys.Seal([]byte("new-secret"), repo.IdentityProviderSecretAAD("a"))
		row.SecretCiphertext, row.SecretNonce, row.SecretKeyID = fresh.Ciphertext, fresh.Nonce, fresh.KeyID
		inner.rows["a"] = row
	}}

	res, err := ReencryptIdentityProviderSecrets(context.Background(), store, rotated)

	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != 1 || res.Rewrapped != 0 {
		t.Fatalf("a concurrently edited row must be skipped, not overwritten: %+v", res)
	}
	if got := openRow(t, oldKeys, inner.rows["a"]); got != "new-secret" {
		t.Fatalf("the Operator's edit was lost: %q", got)
	}
}

type racingStore struct {
	*fakeIdentityProviderStore
	onList func()
}

func (s *racingStore) List(ctx context.Context) ([]repo.IdentityProvider, error) {
	rows, err := s.fakeIdentityProviderStore.List(ctx)
	s.onList()
	return rows, err
}
