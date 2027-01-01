package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
)

func b64Key(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func TestRotateSecretKey_MovesStoredSecretsToTheFirstKeyAndReports(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	providers := repo.NewIdentityProviderRepository(pool)
	t.Setenv("OLD_KEY", b64Key(1))
	t.Setenv("NEW_KEY", b64Key(2))

	oldRing, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), "k1=env:OLD_KEY")
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := oldRing.Seal([]byte("topsecret"), repo.IdentityProviderSecretAAD("gh"))
	if err := providers.Create(ctx, repo.IdentityProvider{
		ID: "gh", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "c", Enabled: true,
		SecretCiphertext: sealed.Ciphertext, SecretNonce: sealed.Nonce, SecretKeyID: sealed.KeyID,
	}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err = rotateSecretKey(ctx, providers, "k2=env:NEW_KEY,k1=env:OLD_KEY", &out)

	if err != nil {
		t.Fatalf("rotateSecretKey: %v", err)
	}
	got, _ := providers.Get(ctx, "gh")
	if got.SecretKeyID != "k2" {
		t.Fatalf("key id = %q, want k2", got.SecretKeyID)
	}
	if !strings.Contains(out.String(), "rewrapped=1") || !strings.Contains(out.String(), "active_key=k2") {
		t.Fatalf("summary missing counts: %q", out.String())
	}
	if strings.Contains(out.String(), "topsecret") {
		t.Fatal("output must never contain secrets")
	}
}

func TestRotateSecretKey_FailsWhenTheOldKeyWasDroppedFromTheKeyring(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	providers := repo.NewIdentityProviderRepository(pool)
	t.Setenv("OLD_KEY", b64Key(1))
	t.Setenv("NEW_KEY", b64Key(2))
	oldRing, _ := secretbox.LoadKeyring(ctx, secretref.NewResolver(), "k1=env:OLD_KEY")
	sealed, _ := oldRing.Seal([]byte("s"), repo.IdentityProviderSecretAAD("gh"))
	if err := providers.Create(ctx, repo.IdentityProvider{
		ID: "gh", Type: repo.IdentityProviderTypeGitHub, DisplayName: "GitHub", ClientID: "c", Enabled: true,
		SecretCiphertext: sealed.Ciphertext, SecretNonce: sealed.Nonce, SecretKeyID: sealed.KeyID,
	}); err != nil {
		t.Fatal(err)
	}

	err := rotateSecretKey(ctx, providers, "k2=env:NEW_KEY", &bytes.Buffer{})

	if err == nil || !strings.Contains(err.Error(), "gh") {
		t.Fatalf("want an error naming gh, got %v", err)
	}
}
