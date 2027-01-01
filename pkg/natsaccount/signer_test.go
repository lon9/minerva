package natsaccount_test

import (
	"context"
	"testing"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/lon9/minerva/pkg/natsaccount"
)

func newSigner(t *testing.T) (*natsaccount.KeySigner, *natsaccount.MemoryKeyStore) {
	t.Helper()
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	_, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	return signer, store
}

func TestEnsureOperatorKey_IsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()

	first, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)
	second, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)

	require.Equal(t, first, second, "a second call must not rotate the operator key")
	require.True(t, nkeys.IsValidPublicOperatorKey(first))
}

func TestNewKeySigner_FailsWhenOperatorKeyIsMissing(t *testing.T) {
	_, err := natsaccount.NewKeySigner(context.Background(), natsaccount.NewMemoryKeyStore(), "operator")

	require.ErrorIs(t, err, natsaccount.ErrKeyNotFound)
}

func TestKeySigner_NewAccountKeysStoresOnlyTheSigningKeySeed(t *testing.T) {
	ctx := context.Background()
	signer, store := newSigner(t)

	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	require.True(t, nkeys.IsValidPublicAccountKey(keys.AccountPublicKey))
	require.True(t, nkeys.IsValidPublicAccountKey(keys.SigningPublicKey))
	require.NotEqual(t, keys.AccountPublicKey, keys.SigningPublicKey)
	seed, err := store.Get(ctx, keys.SigningKeyRef)
	require.NoError(t, err)
	kp, err := nkeys.FromSeed(seed)
	require.NoError(t, err)
	pub, _ := kp.PublicKey()
	require.Equal(t, keys.SigningPublicKey, pub)
	// アカウント本体の秘密鍵は保存しない(署名鍵経由でしかuserを発行しないため)。
	require.Equal(t, 2, store.Len(), "operator seed + one signing key seed")
}

func TestKeySigner_SignAccountIsIssuedByTheOperator(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	token, err := signer.SignAccount(ctx, jwt.NewAccountClaims(keys.AccountPublicKey))
	require.NoError(t, err)

	claims, err := jwt.DecodeAccountClaims(token)
	require.NoError(t, err)
	require.Equal(t, signer.OperatorPublicKey(), claims.Issuer)
	require.Equal(t, keys.AccountPublicKey, claims.Subject)
}

func TestKeySigner_SignDeleteRequestIsSelfSignedByTheOperatorAndListsTheAccounts(t *testing.T) {
	// Arrange
	ctx := context.Background()
	signer, _ := newSigner(t)
	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	// Act
	token, err := signer.SignDeleteRequest(ctx, []string{keys.AccountPublicKey})

	// Assert
	require.NoError(t, err)
	claims, err := jwt.DecodeGeneric(token)
	require.NoError(t, err)
	require.Equal(t, signer.OperatorPublicKey(), claims.Issuer)
	require.Equal(t, claims.Issuer, claims.Subject, "the resolver only accepts a self-signed request")
	require.Equal(t, []any{keys.AccountPublicKey}, claims.Data["accounts"])
}

func TestKeySigner_SignDeleteRequestRejectsAnEmptyOrMalformedList(t *testing.T) {
	// Arrange
	ctx := context.Background()
	signer, _ := newSigner(t)

	// Act
	_, errEmpty := signer.SignDeleteRequest(ctx, nil)
	_, errBad := signer.SignDeleteRequest(ctx, []string{"not-an-account-key"})

	// Assert
	require.Error(t, errEmpty)
	require.Error(t, errBad)
}

func TestKeySigner_SignUserIsIssuedByTheAccountSigningKey(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)
	userKP, err := nkeys.CreateUser()
	require.NoError(t, err)
	userPub, _ := userKP.PublicKey()
	claims := jwt.NewUserClaims(userPub)
	claims.IssuerAccount = keys.AccountPublicKey

	token, err := signer.SignUser(ctx, keys.SigningKeyRef, claims)
	require.NoError(t, err)

	decoded, err := jwt.DecodeUserClaims(token)
	require.NoError(t, err)
	require.Equal(t, keys.SigningPublicKey, decoded.Issuer)
	require.Equal(t, keys.AccountPublicKey, decoded.IssuerAccount)
}

func TestKeySigner_SignUserRefusesClaimsWithoutIssuerAccount(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)
	userKP, _ := nkeys.CreateUser()
	userPub, _ := userKP.PublicKey()

	_, err = signer.SignUser(ctx, keys.SigningKeyRef, jwt.NewUserClaims(userPub))

	require.Error(t, err)
}

func TestKeySigner_SignUserWithUnknownOrDeletedKeyFails(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)
	userKP, _ := nkeys.CreateUser()
	userPub, _ := userKP.PublicKey()
	claims := jwt.NewUserClaims(userPub)
	claims.IssuerAccount = keys.AccountPublicKey
	_, err = signer.SignUser(ctx, keys.SigningKeyRef, claims)
	require.NoError(t, err, "warms the signer's key cache")

	require.NoError(t, signer.DeleteSigningKey(ctx, keys.SigningKeyRef))
	_, afterDelete := signer.SignUser(ctx, keys.SigningKeyRef, claims)
	_, unknown := signer.SignUser(ctx, "sk-unknown", claims)

	require.ErrorIs(t, afterDelete, natsaccount.ErrKeyNotFound, "a deleted key must not be served from the cache")
	require.ErrorIs(t, unknown, natsaccount.ErrKeyNotFound)
}

func TestKeySigner_DeleteSigningKeyIsIdempotent(t *testing.T) {
	signer, _ := newSigner(t)

	require.NoError(t, signer.DeleteSigningKey(context.Background(), "sk-never-existed"))
}

func TestSecretKeyStore_RoundTripsASeedThroughAKubernetesSecret(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := natsaccount.NewSecretKeyStore(client.CoreV1().Secrets("pubsub"))

	require.NoError(t, store.Put(ctx, "sk-abc", []byte("SEED")))
	got, err := store.Get(ctx, "sk-abc")

	require.NoError(t, err)
	require.Equal(t, []byte("SEED"), got)
	secret, err := client.CoreV1().Secrets("pubsub").Get(ctx, "sk-abc", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, corev1.SecretTypeOpaque, secret.Type)
	require.Equal(t, "pubsub-admin", secret.Labels["app.kubernetes.io/managed-by"])
}

func TestSecretKeyStore_PutIsIdempotentForTheSameSeedButNeverOverwrites(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewSecretKeyStore(fake.NewSimpleClientset().CoreV1().Secrets("pubsub"))
	require.NoError(t, store.Put(ctx, "sk-abc", []byte("SEED")))

	require.NoError(t, store.Put(ctx, "sk-abc", []byte("SEED")))
	err := store.Put(ctx, "sk-abc", []byte("OTHER"))

	require.ErrorIs(t, err, natsaccount.ErrKeyExists)
	got, _ := store.Get(ctx, "sk-abc")
	require.Equal(t, []byte("SEED"), got)
}

func TestSecretKeyStore_MissingKeyAndDeleteSemantics(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewSecretKeyStore(fake.NewSimpleClientset().CoreV1().Secrets("pubsub"))

	_, err := store.Get(ctx, "sk-missing")
	require.ErrorIs(t, err, natsaccount.ErrKeyNotFound)
	require.NoError(t, store.Delete(ctx, "sk-missing"), "deleting an absent key is a no-op")
	require.NoError(t, store.Put(ctx, "sk-abc", []byte("SEED")))
	require.NoError(t, store.Delete(ctx, "sk-abc"))
	_, err = store.Get(ctx, "sk-abc")
	require.ErrorIs(t, err, natsaccount.ErrKeyNotFound)
}

func TestKeySigner_WorksOverTheSecretKeyStore(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewSecretKeyStore(fake.NewSimpleClientset().CoreV1().Secrets("pubsub"))
	_, err := natsaccount.EnsureOperatorKey(ctx, store, "operator")
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)

	keys, err := signer.NewAccountKeys(ctx)

	require.NoError(t, err)
	_, err = store.Get(ctx, keys.SigningKeyRef)
	require.NoError(t, err)
}

func TestKeySigner_SigningPublicKeyMatchesTheStoredSeed(t *testing.T) {
	ctx := context.Background()
	signer, _ := newSigner(t)
	keys, err := signer.NewAccountKeys(ctx)
	require.NoError(t, err)

	pub, err := signer.SigningPublicKey(ctx, keys.SigningKeyRef)

	require.NoError(t, err)
	require.Equal(t, keys.SigningPublicKey, pub)
}

func TestKeySigner_SigningPublicKeyOfUnknownRefFails(t *testing.T) {
	signer, _ := newSigner(t)

	_, err := signer.SigningPublicKey(context.Background(), "missing")

	require.ErrorIs(t, err, natsaccount.ErrKeyNotFound)
}
