package hydralogin_test

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeProviderStore struct {
	rows  []repo.IdentityProvider
	err   error
	calls int
}

func (f *fakeProviderStore) List(context.Context) ([]repo.IdentityProvider, error) {
	f.calls++
	return f.rows, f.err
}

func testKeyring(t *testing.T) *secretbox.Keyring {
	t.Helper()
	key := make([]byte, secretbox.KeySize)
	_, _ = rand.Read(key)
	kr, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": key})
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

func configRow(id, ref string) repo.IdentityProvider {
	return repo.IdentityProvider{
		ID: id, Type: repo.IdentityProviderTypeOIDC, DisplayName: id + " name", Issuer: "https://sso.example.com",
		ClientID: "cid", Enabled: true, Source: repo.IdentityProviderSourceConfig, SecretRef: ref,
		UpdatedAt: time.Unix(100, 0),
	}
}

func newRegistry(store *fakeProviderStore, kr *secretbox.Keyring) *hydralogin.DBProviderRegistry {
	return &hydralogin.DBProviderRegistry{
		Store: store, Secrets: secretref.NewResolver(), Keys: kr,
		RedirectURL: "https://iam.example.com/iam/login/callback",
	}
}

func TestDBProviderRegistry_ServesEnabledProvidersOnly(t *testing.T) {
	t.Setenv("REG_SECRET", "s")
	off := configRow("off", "env:REG_SECRET")
	off.Enabled = false
	store := &fakeProviderStore{rows: []repo.IdentityProvider{configRow("b-corp", "env:REG_SECRET"), off, configRow("a-corp", "env:REG_SECRET")}}
	reg := newRegistry(store, nil)

	infos, err := reg.Enabled(t.Context())

	if err != nil || len(infos) != 2 || infos[0].ID != "a-corp" || infos[1].ID != "b-corp" || infos[0].DisplayName != "a-corp name" {
		t.Fatalf("Enabled: %v %+v", err, infos)
	}
	if _, err := reg.Provider(t.Context(), "off"); !errors.Is(err, hydralogin.ErrProviderNotFound) {
		t.Fatalf("disabled: got %v", err)
	}
	if _, err := reg.Provider(t.Context(), "nope"); !errors.Is(err, hydralogin.ErrProviderNotFound) {
		t.Fatalf("unknown: got %v", err)
	}
	if p, err := reg.Provider(t.Context(), "a-corp"); err != nil || p == nil {
		t.Fatalf("Provider: %v", err)
	}
}

func TestDBProviderRegistry_DecryptsAPISourcedSecret(t *testing.T) {
	kr := testKeyring(t)
	sealed, _ := kr.Seal([]byte("api-secret"), repo.IdentityProviderSecretAAD("github"))
	row := repo.IdentityProvider{
		ID: "github", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", Enabled: true,
		Source: repo.IdentityProviderSourceAPI, SecretCiphertext: sealed.Ciphertext, SecretNonce: sealed.Nonce, SecretKeyID: sealed.KeyID,
	}
	reg := newRegistry(&fakeProviderStore{rows: []repo.IdentityProvider{row}}, kr)

	if err := reg.Validate(t.Context()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if _, err := reg.Provider(t.Context(), "github"); err != nil {
		t.Fatalf("Provider: %v", err)
	}
}

func TestDBProviderRegistry_ValidateFailsOnUnresolvableSecretOrUndecryptableCiphertext(t *testing.T) {
	bad := repo.IdentityProvider{ID: "gh", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GH", ClientID: "c", Enabled: true,
		Source: repo.IdentityProviderSourceAPI, SecretCiphertext: []byte("garbage"), SecretNonce: []byte("n"), SecretKeyID: "k1"}

	for name, c := range map[string]struct {
		row repo.IdentityProvider
		kr  *secretbox.Keyring
	}{
		"unset env ref":          {configRow("a", "env:REG_NEVER_SET"), nil},
		"bad ciphertext":         {bad, testKeyring(t)},
		"api secret without key": {bad, nil},
	} {
		t.Run(name, func(t *testing.T) {
			reg := newRegistry(&fakeProviderStore{rows: []repo.IdentityProvider{c.row}}, c.kr)
			if err := reg.Validate(t.Context()); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestDBProviderRegistry_OneBrokenProviderDoesNotHideOthersAtRuntime(t *testing.T) {
	t.Setenv("REG_SECRET", "s")
	store := &fakeProviderStore{rows: []repo.IdentityProvider{configRow("good", "env:REG_SECRET"), configRow("broken", "env:REG_NEVER_SET")}}
	reg := newRegistry(store, nil)

	infos, err := reg.Enabled(t.Context())

	if err != nil || len(infos) != 1 || infos[0].ID != "good" {
		t.Fatalf("got %v %+v", err, infos)
	}
}

func TestDBProviderRegistry_CachesUntilTTLOrInvalidate(t *testing.T) {
	t.Setenv("REG_SECRET", "s")
	store := &fakeProviderStore{rows: []repo.IdentityProvider{configRow("a", "env:REG_SECRET")}}
	now := time.Unix(1000, 0)
	reg := newRegistry(store, nil)
	reg.Now = func() time.Time { return now }
	reg.CacheTTL = time.Minute

	_, _ = reg.Enabled(t.Context())
	_, _ = reg.Enabled(t.Context())
	if store.calls != 1 {
		t.Fatalf("within TTL: %d store reads, want 1", store.calls)
	}

	store.rows = nil // the Operator disabled/deleted it
	reg.Invalidate()
	infos, _ := reg.Enabled(t.Context())
	if store.calls != 2 || len(infos) != 0 {
		t.Fatalf("after Invalidate: calls=%d infos=%+v", store.calls, infos)
	}

	store.rows = []repo.IdentityProvider{configRow("a", "env:REG_SECRET")}
	now = now.Add(2 * time.Minute)
	infos, _ = reg.Enabled(t.Context())
	if store.calls != 3 || len(infos) != 1 {
		t.Fatalf("after TTL: calls=%d infos=%+v", store.calls, infos)
	}
}

func TestDBProviderRegistry_ServesCachedSetWhenStoreFailsAfterFirstLoad(t *testing.T) {
	t.Setenv("REG_SECRET", "s")
	store := &fakeProviderStore{rows: []repo.IdentityProvider{configRow("a", "env:REG_SECRET")}}
	reg := newRegistry(store, nil)
	_, _ = reg.Enabled(t.Context())
	reg.Invalidate()
	store.err = errors.New("db down")

	infos, err := reg.Enabled(t.Context())

	if err != nil || len(infos) != 1 {
		t.Fatalf("want cached set, got %v %+v", err, infos)
	}
}

func TestDBProviderRegistry_FirstLoadFailureIsAnError(t *testing.T) {
	reg := newRegistry(&fakeProviderStore{err: errors.New("db down")}, nil)

	if _, err := reg.Enabled(t.Context()); err == nil {
		t.Fatal("want error")
	}
}

func TestDBProviderRegistry_RejectsSecretCopiedFromAnotherProvider(t *testing.T) {
	// Arrange: a ciphertext sealed for "github" is pasted into the "gitlab" row.
	kr := testKeyring(t)
	sealed, _ := kr.Seal([]byte("github-secret"), repo.IdentityProviderSecretAAD("github"))
	row := repo.IdentityProvider{
		ID: "gitlab", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitLab", ClientID: "gl", Enabled: true,
		Source: repo.IdentityProviderSourceAPI, SecretCiphertext: sealed.Ciphertext, SecretNonce: sealed.Nonce, SecretKeyID: sealed.KeyID,
	}
	reg := newRegistry(&fakeProviderStore{rows: []repo.IdentityProvider{row}}, kr)

	// Act
	err := reg.Validate(t.Context())

	// Assert
	if err == nil {
		t.Fatal("expected the copied ciphertext to fail to decrypt")
	}
}
