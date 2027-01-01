package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nats-io/jwt/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/natsaccount"
)

func testKeys(store natsaccount.KeyStore) operatorKeys {
	return operatorKeys{identity: store, identityRef: "operator-identity", signing: store, signingRef: "operator"}
}

func identityPub(t *testing.T, ctx context.Context, store natsaccount.KeyStore) string {
	t.Helper()
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator-identity")
	require.NoError(t, err)
	return signer.OperatorPublicKey()
}

func TestGenerateWritesAnOperatorModeSetupTheOperatorKeySigned(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	dir := t.TempDir()

	// Act
	created, err := generate(ctx, testKeys(store), dir)

	// Assert
	require.NoError(t, err)
	require.True(t, created)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	operatorJWT, err := os.ReadFile(filepath.Join(dir, operatorJWTFile))
	require.NoError(t, err)
	claims, err := jwt.DecodeOperatorClaims(string(operatorJWT))
	require.NoError(t, err)
	require.Equal(t, identityPub(t, ctx, store), claims.Subject, "the server trusts the identity key")
	require.Equal(t, jwt.StringList{signer.OperatorPublicKey()}, claims.SigningKeys, "pubsub-admin signs with a listed signing key")
	require.NotEmpty(t, claims.SystemAccount)

	conf, err := os.ReadFile(filepath.Join(dir, confFile))
	require.NoError(t, err)
	require.Contains(t, string(conf), "allow_delete: true")
	require.Contains(t, string(conf), "system_account: "+claims.SystemAccount)

	creds, err := os.ReadFile(filepath.Join(dir, sysCredsFile))
	require.NoError(t, err)
	userJWT, err := jwt.ParseDecoratedJWT(creds)
	require.NoError(t, err)
	userClaims, err := jwt.DecodeUserClaims(userJWT)
	require.NoError(t, err)
	require.Equal(t, claims.SystemAccount, userClaims.Issuer)
}

func TestGenerateKeepsAnExistingCompleteSetup(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	dir := t.TempDir()
	_, err := generate(ctx, testKeys(store), dir)
	require.NoError(t, err)
	before, err := os.ReadFile(filepath.Join(dir, confFile))
	require.NoError(t, err)

	// Act
	created, err := generate(ctx, testKeys(store), dir)

	// Assert
	require.NoError(t, err)
	require.False(t, created)
	after, err := os.ReadFile(filepath.Join(dir, confFile))
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}

func TestGenerateRedoesAnInterruptedRunWithoutRotatingTheOperatorKey(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	dir := t.TempDir()
	_, err := generate(ctx, testKeys(store), dir)
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(dir, confFile)))

	// Act
	created, err := generate(ctx, testKeys(store), dir)

	// Assert
	require.NoError(t, err)
	require.True(t, created)
	operatorJWT, err := os.ReadFile(filepath.Join(dir, operatorJWTFile))
	require.NoError(t, err)
	claims, err := jwt.DecodeOperatorClaims(string(operatorJWT))
	require.NoError(t, err)
	require.Equal(t, identityPub(t, ctx, store), claims.Subject)
	require.Equal(t, jwt.StringList{signer.OperatorPublicKey()}, claims.SigningKeys)
	conf, err := os.ReadFile(filepath.Join(dir, confFile))
	require.NoError(t, err)
	require.Contains(t, string(conf), claims.SystemAccount)
}
