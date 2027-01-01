package hydralogin_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const validProvidersJSON = `[
 {"id":"google","type":"oidc","display_name":"Google","issuer":"https://accounts.google.com","client_id":"g","client_secret_ref":"env:G_SECRET","scopes":["email"]},
 {"id":"github","type":"github","display_name":"GitHub","client_id":"h","client_secret_ref":"file:/run/secrets/gh"}
]`

func TestParseConfigProviders_AcceptsValidEntries(t *testing.T) {
	got, err := hydralogin.ParseConfigProviders(validProvidersJSON, false)

	if err != nil || len(got) != 2 || got[0].ID != "google" || got[1].Type != "github" || got[0].Scopes[0] != "email" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if none, err := hydralogin.ParseConfigProviders("", false); err != nil || none != nil {
		t.Fatalf("empty config: %v %v", none, err)
	}
}

func TestParseConfigProviders_RejectsLiteralSecretWithoutEchoingIt(t *testing.T) {
	raw := `[{"id":"google","type":"oidc","display_name":"G","issuer":"https://accounts.google.com","client_id":"g","client_secret":"hunter2-literal","client_secret_ref":"env:X"}]`

	_, err := hydralogin.ParseConfigProviders(raw, false)

	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("want an error that does not leak the secret, got %v", err)
	}
}

func TestParseConfigProviders_RejectsInvalidEntries(t *testing.T) {
	wrap := func(entry string) string { return "[" + entry + "]" }
	base := func(mod string) string {
		return wrap(`{"id":"a","type":"oidc","display_name":"A","issuer":"https://sso.example.com","client_id":"c","client_secret_ref":"env:X"` + mod + `}`)
	}
	cases := map[string]string{
		"not json":           `{`,
		"not an array":       `{"id":"a"}`,
		"unknown field":      base(`,"extra":1`),
		"bad id":             strings.Replace(base(""), `"id":"a"`, `"id":"Bad_ID"`, 1),
		"http issuer":        strings.Replace(base(""), "https://", "http://", 1),
		"missing ref":        strings.Replace(base(""), `"client_secret_ref":"env:X"`, `"client_secret_ref":""`, 1),
		"unknown type":       strings.Replace(base(""), `"oidc"`, `"saml"`, 1),
		"oidc with base_url": base(`,"base_url":"https://x.example.com"`),
		"github with issuer": wrap(`{"id":"a","type":"github","display_name":"A","issuer":"https://x.example.com","client_id":"c","client_secret_ref":"env:X"}`),
		"duplicate id":       "[" + strings.Trim(base(""), "[]") + "," + strings.Trim(base(""), "[]") + "]",
	}
	for name, raw := range cases {
		if _, err := hydralogin.ParseConfigProviders(raw, false); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestParseConfigProviders_AllowInsecurePermitsHTTPIssuer(t *testing.T) {
	raw := `[{"id":"mock","type":"oidc","display_name":"Mock","issuer":"http://127.0.0.1:9999","client_id":"c","client_secret_ref":"env:X"}]`

	if _, err := hydralogin.ParseConfigProviders(raw, false); err == nil {
		t.Fatal("strict mode must reject http")
	}
	if _, err := hydralogin.ParseConfigProviders(raw, true); err != nil {
		t.Fatalf("insecure mode: %v", err)
	}
}

type fakeSeedStore struct {
	upserted  []repo.IdentityProvider
	kept      []string
	upsertErr error
}

func (f *fakeSeedStore) UpsertFromConfig(_ context.Context, p repo.IdentityProvider) error {
	f.upserted = append(f.upserted, p)
	return f.upsertErr
}

func (f *fakeSeedStore) DeleteConfigExcept(_ context.Context, keep []string) (int64, error) {
	f.kept = keep
	return 0, nil
}

func TestSeedConfigProviders_UpsertsEachEntryAndPrunesTheRest(t *testing.T) {
	providers, _ := hydralogin.ParseConfigProviders(validProvidersJSON, false)
	store := &fakeSeedStore{}

	if err := hydralogin.SeedConfigProviders(t.Context(), store, providers); err != nil {
		t.Fatalf("Seed: %v", err)
	}

	if len(store.upserted) != 2 || store.upserted[0].SecretRef != "env:G_SECRET" || store.upserted[1].SecretRef != "file:/run/secrets/gh" {
		t.Fatalf("upserted = %+v", store.upserted)
	}
	if len(store.kept) != 2 || store.kept[0] != "github" || store.kept[1] != "google" {
		t.Fatalf("kept = %v", store.kept)
	}
}

func TestSeedConfigProviders_PropagatesStoreErrors(t *testing.T) {
	providers, _ := hydralogin.ParseConfigProviders(validProvidersJSON, false)

	err := hydralogin.SeedConfigProviders(t.Context(), &fakeSeedStore{upsertErr: errors.New("conflict")}, providers)

	if err == nil {
		t.Fatal("want error")
	}
}
