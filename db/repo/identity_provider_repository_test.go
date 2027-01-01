package repo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/etag"
)

func configProvider(id string) repo.IdentityProvider {
	return repo.IdentityProvider{
		ID: id, Type: repo.IdentityProviderTypeOIDC, DisplayName: "Corp SSO",
		Issuer: "https://sso.example.com", ClientID: "cid", Scopes: []string{"openid", "email"},
		SecretRef: "env:CORP_SECRET",
	}
}

func apiProvider(id string) repo.IdentityProvider {
	return repo.IdentityProvider{
		ID: id, Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "gh", Enabled: true,
		SecretCiphertext: []byte("ct"), SecretNonce: []byte("nonce"), SecretKeyID: "k1",
	}
}

func TestIdentityProviderRepository_UpsertFromConfigThenGet(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))

	if err := r.UpsertFromConfig(ctx, configProvider("corp-sso")); err != nil {
		t.Fatalf("UpsertFromConfig: %v", err)
	}
	got, err := r.Get(ctx, "corp-sso")

	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Source != repo.IdentityProviderSourceConfig || !got.Enabled || got.SecretRef != "env:CORP_SECRET" ||
		got.SecretCiphertext != nil || len(got.Scopes) != 2 {
		t.Fatalf("unexpected row: %+v", got)
	}
}

func TestIdentityProviderRepository_ReseedUpdatesFieldsButKeepsEnabled(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	r := repo.NewIdentityProviderRepository(pool)
	if err := r.UpsertFromConfig(ctx, configProvider("corp-sso")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE identity_providers SET enabled = false WHERE id = 'corp-sso'`); err != nil {
		t.Fatal(err)
	}
	changed := configProvider("corp-sso")
	changed.ClientID = "cid-2"

	if err := r.UpsertFromConfig(ctx, changed); err != nil {
		t.Fatalf("re-seed: %v", err)
	}
	got, _ := r.Get(ctx, "corp-sso")

	if got.ClientID != "cid-2" || got.Enabled {
		t.Fatalf("want updated client_id and enabled=false preserved, got %+v", got)
	}
}

func TestIdentityProviderRepository_SeedCannotTakeOverAPIProvider(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatal(err)
	}

	err := r.UpsertFromConfig(ctx, configProvider("github"))

	if !errors.Is(err, repo.ErrIdentityProviderIDConflict) {
		t.Fatalf("got %v, want ErrIdentityProviderIDConflict", err)
	}
}

func TestIdentityProviderRepository_CreateStoresCiphertextAndRejectsDuplicate(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, _ := r.Get(ctx, "github")
	if got.Source != repo.IdentityProviderSourceAPI || string(got.SecretCiphertext) != "ct" || got.SecretKeyID != "k1" || got.SecretRef != "" {
		t.Fatalf("unexpected row: %+v", got)
	}
	if err := r.Create(ctx, apiProvider("github")); !errors.Is(err, repo.ErrIdentityProviderIDConflict) {
		t.Fatalf("duplicate: got %v", err)
	}
}

func TestIdentityProviderRepository_GetMissingAndListOrdered(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if _, err := r.Get(ctx, "nope"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
	_ = r.Create(ctx, apiProvider("github"))
	_ = r.UpsertFromConfig(ctx, configProvider("corp-sso"))

	list, err := r.List(ctx)

	if err != nil || len(list) != 2 || list[0].ID != "corp-sso" || list[1].ID != "github" {
		t.Fatalf("List: %v %+v", err, list)
	}
}

func TestIdentityProviderRepository_SchemaRejectsInconsistentRows(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))

	noIssuer := configProvider("a")
	noIssuer.Issuer = ""
	badID := configProvider("Bad_ID")
	noSecret := configProvider("b")
	noSecret.SecretRef = ""

	for name, p := range map[string]repo.IdentityProvider{"oidc without issuer": noIssuer, "invalid id": badID, "config without ref": noSecret} {
		if err := r.UpsertFromConfig(ctx, p); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestIdentityProviderRepository_DeleteConfigExceptKeepsListedAndAPIRows(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	_ = r.UpsertFromConfig(ctx, configProvider("keep-me"))
	_ = r.UpsertFromConfig(ctx, configProvider("drop-me"))
	_ = r.Create(ctx, apiProvider("api-one"))

	n, err := r.DeleteConfigExcept(ctx, []string{"keep-me"})

	if err != nil || n != 1 {
		t.Fatalf("DeleteConfigExcept = %d, %v; want 1 row", n, err)
	}
	list, _ := r.List(ctx)
	if len(list) != 2 || list[0].ID != "api-one" || list[1].ID != "keep-me" {
		t.Fatalf("remaining = %+v", list)
	}
	if n, _ := r.DeleteConfigExcept(ctx, nil); n != 1 {
		t.Fatalf("empty keep list must prune every config row, removed %d", n)
	}
}

func TestIdentityProviderRepository_UpdateReplacesFieldsAndSecretOfAPIRow(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatal(err)
	}
	next := apiProvider("github")
	next.UpdatedAt = storedUpdatedAt(t, r, "github")
	next.DisplayName = "GitHub Enterprise"
	next.BaseURL = "https://ghe.example.com"
	next.SecretCiphertext, next.SecretNonce, next.SecretKeyID = []byte("ct2"), []byte("nonce2"), "k2"

	err := r.Update(ctx, next)
	got, getErr := r.Get(ctx, "github")

	if err != nil || getErr != nil {
		t.Fatalf("Update=%v Get=%v", err, getErr)
	}
	if got.DisplayName != "GitHub Enterprise" || got.BaseURL != "https://ghe.example.com" ||
		string(got.SecretCiphertext) != "ct2" || got.SecretKeyID != "k2" || !got.Enabled {
		t.Fatalf("unexpected row: %+v", got)
	}
}

func TestIdentityProviderRepository_UpdateWithoutSecretKeepsExistingSecret(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatal(err)
	}
	next := apiProvider("github")
	next.UpdatedAt = storedUpdatedAt(t, r, "github")
	next.DisplayName = "Renamed"
	next.SecretCiphertext, next.SecretNonce, next.SecretKeyID = nil, nil, ""

	err := r.Update(ctx, next)
	got, _ := r.Get(ctx, "github")

	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.DisplayName != "Renamed" || string(got.SecretCiphertext) != "ct" || got.SecretKeyID != "k1" {
		t.Fatalf("secret was not kept: %+v", got)
	}
}

func TestIdentityProviderRepository_UpdateRefusesConfigRowAndMissingRow(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.UpsertFromConfig(ctx, configProvider("corp-sso")); err != nil {
		t.Fatal(err)
	}
	cfg := configProvider("corp-sso")
	cfg.DisplayName = "x"

	if err := r.Update(ctx, cfg); !errors.Is(err, repo.ErrIdentityProviderFromConfig) {
		t.Fatalf("config row: got %v, want ErrIdentityProviderFromConfig", err)
	}
	if err := r.Update(ctx, apiProvider("nope")); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("missing row: got %v, want ErrNotFound", err)
	}
}

func TestIdentityProviderRepository_SetEnabledWorksForConfigRowAndReportsMissing(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.UpsertFromConfig(ctx, configProvider("corp-sso")); err != nil {
		t.Fatal(err)
	}

	err := r.SetEnabled(ctx, "corp-sso", false)
	got, _ := r.Get(ctx, "corp-sso")

	if err != nil || got.Enabled {
		t.Fatalf("SetEnabled err=%v enabled=%v", err, got.Enabled)
	}
	if err := r.SetEnabled(ctx, "nope", true); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("missing: got %v, want ErrNotFound", err)
	}
}

func TestIdentityProviderRepository_DeleteRemovesAPIRowOnly(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.UpsertFromConfig(ctx, configProvider("corp-sso")); err != nil {
		t.Fatal(err)
	}
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatal(err)
	}

	if err := r.Delete(ctx, "corp-sso"); !errors.Is(err, repo.ErrIdentityProviderFromConfig) {
		t.Fatalf("config row: got %v, want ErrIdentityProviderFromConfig", err)
	}
	if err := r.Delete(ctx, "github"); err != nil {
		t.Fatalf("Delete api row: %v", err)
	}
	if _, err := r.Get(ctx, "github"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("after delete: got %v, want ErrNotFound", err)
	}
	if err := r.Delete(ctx, "github"); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("second delete: got %v, want ErrNotFound", err)
	}
}

func TestIdentityProviderRepository_RewrapSecretIsCompareAndSwap(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatal(err)
	}
	old := repo.SealedSecret{Ciphertext: []byte("ct"), Nonce: []byte("nonce"), KeyID: "k1"}
	next := repo.SealedSecret{Ciphertext: []byte("ct2"), Nonce: []byte("nonce2"), KeyID: "k2"}

	stale := repo.SealedSecret{Ciphertext: []byte("ct"), Nonce: []byte("other"), KeyID: "k1"}
	if ok, err := r.RewrapSecret(ctx, "github", stale, next); err != nil || ok {
		t.Fatalf("stale read must not write: ok=%v err=%v", ok, err)
	}
	ok, err := r.RewrapSecret(ctx, "github", old, next)
	if err != nil || !ok {
		t.Fatalf("RewrapSecret: ok=%v err=%v", ok, err)
	}

	got, err := r.Get(ctx, "github")
	if err != nil {
		t.Fatal(err)
	}
	if got.SecretKeyID != "k2" || string(got.SecretCiphertext) != "ct2" || string(got.SecretNonce) != "nonce2" {
		t.Fatalf("secret not rewrapped: %+v", got)
	}
	if ok, _ := r.RewrapSecret(ctx, "github", old, next); ok {
		t.Fatal("replaying the old secret must not write again")
	}
}

func TestIdentityProviderRepository_RewrapSecretIgnoresConfigRows(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.UpsertFromConfig(ctx, configProvider("corp-sso")); err != nil {
		t.Fatal(err)
	}

	ok, err := r.RewrapSecret(ctx, "corp-sso", repo.SealedSecret{KeyID: ""}, repo.SealedSecret{Ciphertext: []byte("c"), Nonce: []byte("n"), KeyID: "k"})

	if err != nil || ok {
		t.Fatalf("config rows hold no ciphertext: ok=%v err=%v", ok, err)
	}
}

func TestIdentityProviderRepository_UpdateRefusesARowChangedSinceItWasRead(t *testing.T) {
	ctx := context.Background()
	r := repo.NewIdentityProviderRepository(dbtest.NewPostgres(t))
	if err := r.Create(ctx, apiProvider("github")); err != nil {
		t.Fatal(err)
	}
	read, err := r.Get(ctx, "github")
	if err != nil {
		t.Fatal(err)
	}
	first := read
	first.DisplayName = "first"
	if err := r.Update(ctx, first); err != nil {
		t.Fatalf("Update: %v", err)
	}
	second := read
	second.DisplayName = "second"

	err = r.Update(ctx, second)

	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("Update = %v, want ErrMismatch", err)
	}
}

func storedUpdatedAt(t *testing.T, r *repo.IdentityProviderRepository, id string) time.Time {
	t.Helper()
	p, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p.UpdatedAt
}
