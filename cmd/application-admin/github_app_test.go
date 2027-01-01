package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/secretref"
)

func completeGitHubAppEnv() map[string]string {
	return map[string]string{
		"APPLICATION_ADMIN_GITHUB_APP_ID":                "42",
		"APPLICATION_ADMIN_GITHUB_APP_SLUG":              "minerva-dev",
		"APPLICATION_ADMIN_GITHUB_APP_CLIENT_ID":         "Iv1.abc",
		"APPLICATION_ADMIN_GITHUB_APP_CLIENT_SECRET_REF": "env:GH_CLIENT_SECRET",
		"APPLICATION_ADMIN_GITHUB_APP_PRIVATE_KEY_REF":   "file:/etc/github-app/key.pem",
		"APPLICATION_ADMIN_GITHUB_APP_NAMESPACE":         "paas-system",
	}
}

func getenvFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadGitHubAppConfig_unsetMeansOff(t *testing.T) {
	cfg, err := loadGitHubAppConfig(getenvFrom(nil))

	require.NoError(t, err)
	require.Nil(t, cfg)
}

func TestLoadGitHubAppConfig_readsAllSettings(t *testing.T) {
	cfg, err := loadGitHubAppConfig(getenvFrom(completeGitHubAppEnv()))

	require.NoError(t, err)
	require.EqualValues(t, 42, cfg.AppID)
	require.Equal(t, "minerva-dev", cfg.Slug)
	require.Equal(t, "env:GH_CLIENT_SECRET", cfg.ClientSecretRef)
	require.Equal(t, "paas-system", cfg.InstallationsNamespace)
}

func TestLoadGitHubAppConfig_aPartialSettingNamesWhatIsMissing(t *testing.T) {
	env := completeGitHubAppEnv()
	delete(env, "APPLICATION_ADMIN_GITHUB_APP_PRIVATE_KEY_REF")

	_, err := loadGitHubAppConfig(getenvFrom(env))

	require.ErrorContains(t, err, "APPLICATION_ADMIN_GITHUB_APP_PRIVATE_KEY_REF")
}

func TestLoadGitHubAppConfig_rejectsABadAppIDOrNamespace(t *testing.T) {
	for key, bad := range map[string]string{
		"APPLICATION_ADMIN_GITHUB_APP_ID":        "abc",
		"APPLICATION_ADMIN_GITHUB_APP_NAMESPACE": "Not A Namespace",
	} {
		env := completeGitHubAppEnv()
		env[key] = bad

		_, err := loadGitHubAppConfig(getenvFrom(env))

		require.ErrorContains(t, err, key)
	}
}

func TestNewGitHubAppClient_resolvesSecretsAndRejectsAnUnreadableKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyFile := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600))
	t.Setenv("GH_CLIENT_SECRET", "sekret")
	cfg := &githubAppConfig{AppID: 42, Slug: "s", ClientID: "c", ClientSecretRef: "env:GH_CLIENT_SECRET", PrivateKeyRef: "file:" + keyFile, InstallationsNamespace: "paas-system"}

	client, secret, err := newGitHubAppClient(context.Background(), cfg, secretref.NewResolver())

	require.NoError(t, err)
	require.NotNil(t, client)
	require.Equal(t, "sekret", secret)

	cfg.PrivateKeyRef = "env:GH_CLIENT_SECRET"
	_, _, err = newGitHubAppClient(context.Background(), cfg, secretref.NewResolver())
	require.ErrorContains(t, err, "private key")
	require.NotContains(t, err.Error(), "sekret")

	cfg.PrivateKeyRef = "env:UNSET_VARIABLE"
	_, _, err = newGitHubAppClient(context.Background(), cfg, secretref.NewResolver())
	require.Error(t, err)
}
