package admin

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
)

type fakeIdentityProviderStore struct {
	rows map[string]repo.IdentityProvider
}

func newFakeIdentityProviderStore(rows ...repo.IdentityProvider) *fakeIdentityProviderStore {
	s := &fakeIdentityProviderStore{rows: map[string]repo.IdentityProvider{}}
	for _, r := range rows {
		s.rows[r.ID] = r
	}
	return s
}

func (s *fakeIdentityProviderStore) Create(_ context.Context, p repo.IdentityProvider) error {
	if _, ok := s.rows[p.ID]; ok {
		return repo.ErrIdentityProviderIDConflict
	}
	p.Source = repo.IdentityProviderSourceAPI
	s.rows[p.ID] = p
	return nil
}

func (s *fakeIdentityProviderStore) Get(_ context.Context, id string) (repo.IdentityProvider, error) {
	p, ok := s.rows[id]
	if !ok {
		return repo.IdentityProvider{}, repo.ErrNotFound
	}
	return p, nil
}

func (s *fakeIdentityProviderStore) List(context.Context) ([]repo.IdentityProvider, error) {
	out := make([]repo.IdentityProvider, 0, len(s.rows))
	for _, r := range s.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *fakeIdentityProviderStore) Update(_ context.Context, p repo.IdentityProvider) error {
	cur, ok := s.rows[p.ID]
	if !ok {
		return repo.ErrNotFound
	}
	if cur.Source == repo.IdentityProviderSourceConfig {
		return repo.ErrIdentityProviderFromConfig
	}
	cur.DisplayName, cur.Issuer, cur.BaseURL, cur.ClientID, cur.Scopes = p.DisplayName, p.Issuer, p.BaseURL, p.ClientID, p.Scopes
	if p.SecretCiphertext != nil {
		cur.SecretCiphertext, cur.SecretNonce, cur.SecretKeyID = p.SecretCiphertext, p.SecretNonce, p.SecretKeyID
	}
	s.rows[p.ID] = cur
	return nil
}

func (s *fakeIdentityProviderStore) SetEnabled(_ context.Context, id string, enabled bool) error {
	cur, ok := s.rows[id]
	if !ok {
		return repo.ErrNotFound
	}
	cur.Enabled = enabled
	s.rows[id] = cur
	return nil
}

func (s *fakeIdentityProviderStore) Delete(_ context.Context, id string) error {
	cur, ok := s.rows[id]
	if !ok {
		return repo.ErrNotFound
	}
	if cur.Source == repo.IdentityProviderSourceConfig {
		return repo.ErrIdentityProviderFromConfig
	}
	delete(s.rows, id)
	return nil
}

func testKeyring(t *testing.T) *secretbox.Keyring {
	t.Helper()
	k, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func configRow(id string, enabled bool) repo.IdentityProvider {
	return repo.IdentityProvider{
		ID: id, Type: repo.IdentityProviderTypeOIDC, DisplayName: "Google", Issuer: "https://accounts.google.com",
		ClientID: "cid", Enabled: enabled, Source: repo.IdentityProviderSourceConfig, SecretRef: "env:S",
	}
}

func apiRow(id string, enabled bool) repo.IdentityProvider {
	return repo.IdentityProvider{
		ID: id, Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", Enabled: enabled,
		Source: repo.IdentityProviderSourceAPI, SecretCiphertext: []byte("ct"), SecretNonce: []byte("n"), SecretKeyID: "k1",
	}
}

func newIdentityProviderService(t *testing.T, store *fakeIdentityProviderStore, invalidations *int) *IdentityProviderService {
	t.Helper()
	return NewIdentityProviderService(store, testKeyring(t), func() { *invalidations++ })
}

func TestIdentityProviderService_CreateEncryptsSecretAndInvalidatesCache(t *testing.T) {
	store := newFakeIdentityProviderStore()
	var invalidations int
	svc := newIdentityProviderService(t, store, &invalidations)

	got, err := svc.Create(context.Background(), IdentityProviderInput{
		ID: "github", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", ClientSecret: "s3cret", Enabled: true,
	})

	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	stored := store.rows["github"]
	if string(stored.SecretCiphertext) == "s3cret" || len(stored.SecretCiphertext) == 0 || stored.SecretKeyID != "k1" {
		t.Fatalf("secret not sealed: %+v", stored)
	}
	plain, err := testKeyring(t).Open(secretbox.Sealed{Ciphertext: stored.SecretCiphertext, Nonce: stored.SecretNonce, KeyID: stored.SecretKeyID}, repo.IdentityProviderSecretAAD("github"))
	if err != nil || string(plain) != "s3cret" {
		t.Fatalf("stored secret does not decrypt to the input: %q, %v", plain, err)
	}
	if got.Source != repo.IdentityProviderSourceAPI || invalidations != 1 {
		t.Fatalf("source=%q invalidations=%d", got.Source, invalidations)
	}
}

func TestIdentityProviderService_CreateRejectsInvalidInput(t *testing.T) {
	cases := map[string]IdentityProviderInput{
		"missing secret": {ID: "github", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh"},
		"bad id":         {ID: "GitHub", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", ClientSecret: "s"},
		"http issuer":    {ID: "corp", Type: repo.IdentityProviderTypeOIDC, DisplayName: "Corp", Issuer: "http://sso.example.com", ClientID: "c", ClientSecret: "s"},
		"unknown type":   {ID: "corp", Type: "saml", DisplayName: "Corp", ClientID: "c", ClientSecret: "s"},
		"oversize secret": {ID: "github", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh",
			ClientSecret: strings.Repeat("x", maxIdentityProviderSecretBytes+1)},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			store := newFakeIdentityProviderStore()
			var invalidations int
			svc := newIdentityProviderService(t, store, &invalidations)

			_, err := svc.Create(context.Background(), in)

			if !errors.Is(err, ErrInvalidIdentityProvider) {
				t.Fatalf("got %v, want ErrInvalidIdentityProvider", err)
			}
			if len(store.rows) != 0 || invalidations != 0 {
				t.Fatalf("rejected input must not write: rows=%d invalidations=%d", len(store.rows), invalidations)
			}
		})
	}
}

func TestIdentityProviderService_InvalidInputErrorNeverEchoesSecret(t *testing.T) {
	svc := newIdentityProviderService(t, newFakeIdentityProviderStore(), new(int))

	_, err := svc.Create(context.Background(), IdentityProviderInput{
		ID: "Bad ID", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", ClientSecret: "topsecret-value",
	})

	if err == nil || strings.Contains(err.Error(), "topsecret-value") {
		t.Fatalf("error must not contain the secret: %v", err)
	}
}

func TestIdentityProviderService_CreateDuplicateIDReportsConflict(t *testing.T) {
	store := newFakeIdentityProviderStore(configRow("google", true))
	svc := newIdentityProviderService(t, store, new(int))

	_, err := svc.Create(context.Background(), IdentityProviderInput{
		ID: "google", Type: repo.IdentityProviderTypeGitHub, DisplayName: "x", ClientID: "c", ClientSecret: "s",
	})

	if !errors.Is(err, repo.ErrIdentityProviderIDConflict) {
		t.Fatalf("got %v, want ErrIdentityProviderIDConflict", err)
	}
}

func TestIdentityProviderService_UpdateKeepsSecretWhenBlankAndReplacesWhenGiven(t *testing.T) {
	store := newFakeIdentityProviderStore(apiRow("github", true))
	var invalidations int
	svc := newIdentityProviderService(t, store, &invalidations)
	in := IdentityProviderInput{ID: "github", DisplayName: "GitHub 2", ClientID: "gh2"}

	if _, err := svc.Update(context.Background(), in); err != nil {
		t.Fatalf("Update without secret: %v", err)
	}
	if string(store.rows["github"].SecretCiphertext) != "ct" {
		t.Fatal("blank client_secret must keep the stored secret")
	}
	in.ClientSecret = "new-secret"
	if _, err := svc.Update(context.Background(), in); err != nil {
		t.Fatalf("Update with secret: %v", err)
	}

	if string(store.rows["github"].SecretCiphertext) == "ct" || store.rows["github"].DisplayName != "GitHub 2" || invalidations != 2 {
		t.Fatalf("unexpected row/invalidations: %+v %d", store.rows["github"], invalidations)
	}
}

func TestIdentityProviderService_UpdateValidatesAgainstStoredType(t *testing.T) {
	store := newFakeIdentityProviderStore(apiRow("github", true))
	svc := newIdentityProviderService(t, store, new(int))

	_, err := svc.Update(context.Background(), IdentityProviderInput{
		ID: "github", DisplayName: "GitHub", ClientID: "gh", Issuer: "https://sso.example.com",
	})

	if !errors.Is(err, ErrInvalidIdentityProvider) {
		t.Fatalf("got %v, want ErrInvalidIdentityProvider (issuer is oidc-only)", err)
	}
}

func TestIdentityProviderService_UpdateAndDeleteRefuseConfigRows(t *testing.T) {
	store := newFakeIdentityProviderStore(configRow("google", true), apiRow("github", true))
	svc := newIdentityProviderService(t, store, new(int))

	_, updErr := svc.Update(context.Background(), IdentityProviderInput{ID: "google", DisplayName: "x", ClientID: "c", Issuer: "https://accounts.google.com"})
	delErr := svc.Delete(context.Background(), "google")

	if !errors.Is(updErr, repo.ErrIdentityProviderFromConfig) || !errors.Is(delErr, repo.ErrIdentityProviderFromConfig) {
		t.Fatalf("update=%v delete=%v, want ErrIdentityProviderFromConfig", updErr, delErr)
	}
}

func TestIdentityProviderService_CannotDisableOrDeleteLastEnabledProvider(t *testing.T) {
	store := newFakeIdentityProviderStore(configRow("google", false), apiRow("github", true))
	var invalidations int
	svc := newIdentityProviderService(t, store, &invalidations)

	_, disableErr := svc.SetEnabled(context.Background(), "github", false)
	deleteErr := svc.Delete(context.Background(), "github")

	if !errors.Is(disableErr, ErrLastIdentityProvider) || !errors.Is(deleteErr, ErrLastIdentityProvider) {
		t.Fatalf("disable=%v delete=%v, want ErrLastIdentityProvider", disableErr, deleteErr)
	}
	if !store.rows["github"].Enabled || invalidations != 0 {
		t.Fatal("a refused change must not be applied")
	}
}

func TestIdentityProviderService_DisablingOneOfTwoSucceedsAndEnablingAlwaysSucceeds(t *testing.T) {
	store := newFakeIdentityProviderStore(configRow("google", true), apiRow("github", true))
	var invalidations int
	svc := newIdentityProviderService(t, store, &invalidations)

	got, err := svc.SetEnabled(context.Background(), "github", false)
	if err != nil || got.Enabled {
		t.Fatalf("disable: %+v, %v", got, err)
	}
	got, err = svc.SetEnabled(context.Background(), "github", true)

	if err != nil || !got.Enabled || invalidations != 2 {
		t.Fatalf("enable: %+v, %v, invalidations=%d", got, err, invalidations)
	}
}

func TestIdentityProviderService_DeletingDisabledProviderIsAllowed(t *testing.T) {
	store := newFakeIdentityProviderStore(configRow("google", true), apiRow("github", false))
	svc := newIdentityProviderService(t, store, new(int))

	if err := svc.Delete(context.Background(), "github"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := store.rows["github"]; ok {
		t.Fatal("row still present")
	}
}

func TestIdentityProviderService_SetEnabledAndDeleteReportMissing(t *testing.T) {
	svc := newIdentityProviderService(t, newFakeIdentityProviderStore(), new(int))

	_, setErr := svc.SetEnabled(context.Background(), "nope", true)
	delErr := svc.Delete(context.Background(), "nope")

	if !errors.Is(setErr, repo.ErrNotFound) || !errors.Is(delErr, repo.ErrNotFound) {
		t.Fatalf("set=%v delete=%v, want ErrNotFound", setErr, delErr)
	}
}
