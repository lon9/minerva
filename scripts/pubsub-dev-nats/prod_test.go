package main

import (
	"context"
	"testing"

	"github.com/nats-io/jwt/v2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/lon9/minerva/pkg/natsaccount"
)

func prodTarget(client *fake.Clientset) secretTarget {
	return secretTarget{
		tenantSecrets: client.CoreV1().Secrets("nats-tenant"),
		adminSecrets:  client.CoreV1().Secrets("pubsub"),
		authName:      "nats-tenant-auth",
		credsName:     "nats-system-creds",
	}
}

func TestBootstrapSecretsWritesTheSecretsTheChartsMount(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()

	// Act
	created, err := bootstrapSecrets(ctx, testKeys(store), prodTarget(client))

	// Assert
	require.NoError(t, err)
	require.True(t, created)
	auth, err := client.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)
	claims, err := jwt.DecodeOperatorClaims(string(auth.Data[operatorJWTFile]))
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	require.Equal(t, identityPub(t, ctx, store), claims.Subject)
	require.Equal(t, jwt.StringList{signer.OperatorPublicKey()}, claims.SigningKeys)
	authConf := string(auth.Data[authConfFile])
	require.Contains(t, authConf, "operator: /etc/nats-auth/operator.jwt")
	require.Contains(t, authConf, "system_account: "+claims.SystemAccount)
	require.Contains(t, authConf, "resolver_preload")
	require.NotContains(t, authConf, "resolver {", "the chart's nats.conf owns the resolver block")

	creds, err := client.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.NoError(t, err)
	userJWT, err := jwt.ParseDecoratedJWT(creds.Data[sysCredsFile])
	require.NoError(t, err)
	userClaims, err := jwt.DecodeUserClaims(userJWT)
	require.NoError(t, err)
	require.Equal(t, claims.SystemAccount, userClaims.Issuer)
}

func TestBootstrapSecretsKeepsAnExistingSetup(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	_, err := bootstrapSecrets(ctx, testKeys(store), prodTarget(client))
	require.NoError(t, err)
	before, err := client.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)

	// Act
	created, err := bootstrapSecrets(ctx, testKeys(store), prodTarget(client))

	// Assert
	require.NoError(t, err)
	require.False(t, created)
	after, err := client.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, before.Data, after.Data)
}

func TestBootstrapSecretsRedoesAnInterruptedRunByReplacingTheCreds(t *testing.T) {
	// Arrange: the creds Secret was written but the auth Secret (written last)
	// never was, so the creds belong to a system account no server knows.
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	_, err := bootstrapSecrets(ctx, testKeys(store), prodTarget(client))
	require.NoError(t, err)
	staleCreds, err := client.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.NoError(t, err)
	require.NoError(t, client.CoreV1().Secrets("nats-tenant").Delete(ctx, "nats-tenant-auth", metav1.DeleteOptions{}))

	// Act
	created, err := bootstrapSecrets(ctx, testKeys(store), prodTarget(client))

	// Assert
	require.NoError(t, err)
	require.True(t, created)
	auth, err := client.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)
	claims, err := jwt.DecodeOperatorClaims(string(auth.Data[operatorJWTFile]))
	require.NoError(t, err)
	creds, err := client.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.NoError(t, err)
	require.NotEqual(t, staleCreds.Data[sysCredsFile], creds.Data[sysCredsFile])
	userJWT, err := jwt.ParseDecoratedJWT(creds.Data[sysCredsFile])
	require.NoError(t, err)
	userClaims, err := jwt.DecodeUserClaims(userJWT)
	require.NoError(t, err)
	require.Equal(t, claims.SystemAccount, userClaims.Issuer)
}

func authOperatorClaims(t *testing.T, client *fake.Clientset) *jwt.OperatorClaims {
	t.Helper()
	auth, err := client.CoreV1().Secrets("nats-tenant").Get(context.Background(), "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)
	claims, err := jwt.DecodeOperatorClaims(string(auth.Data[operatorJWTFile]))
	require.NoError(t, err)
	return claims
}

func TestRotateSigningKeyListsTheNewKeyBesideTheOldAndKeepsTheRest(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	keys := testKeys(store)
	_, err := bootstrapSecrets(ctx, keys, prodTarget(client))
	require.NoError(t, err)
	before := authOperatorClaims(t, client)
	authBefore, err := client.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)

	// Act
	newPub, err := rotateSigningKey(ctx, keys, "operator-2", prodTarget(client))

	// Assert
	require.NoError(t, err)
	after := authOperatorClaims(t, client)
	newSigner, err := natsaccount.NewKeySigner(ctx, store, "operator-2")
	require.NoError(t, err)
	oldSigner, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)
	require.Equal(t, newSigner.OperatorPublicKey(), newPub)
	require.ElementsMatch(t, []string{oldSigner.OperatorPublicKey(), newPub}, after.SigningKeys)
	require.Equal(t, before.Subject, after.Subject, "the trust root never changes")
	require.Equal(t, before.SystemAccount, after.SystemAccount)
	authAfter, err := client.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, authBefore.Data[authConfFile], authAfter.Data[authConfFile], "auth.conf (system account, preload) is untouched")
}

func TestRotateSigningKeyRefusesToReuseAnExistingKey(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	keys := testKeys(store)
	_, err := bootstrapSecrets(ctx, keys, prodTarget(client))
	require.NoError(t, err)

	_, err = rotateSigningKey(ctx, keys, "operator", prodTarget(client))

	require.Error(t, err, "rotating onto the current key would silently do nothing")
}

func TestRetireSigningKeyRemovesOnlyThatKeyFromTheOperatorJWT(t *testing.T) {
	// Arrange
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	keys := testKeys(store)
	_, err := bootstrapSecrets(ctx, keys, prodTarget(client))
	require.NoError(t, err)
	newPub, err := rotateSigningKey(ctx, keys, "operator-2", prodTarget(client))
	require.NoError(t, err)
	oldSigner, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)

	// Act
	err = retireSigningKey(ctx, keys, oldSigner.OperatorPublicKey(), prodTarget(client))

	// Assert
	require.NoError(t, err)
	require.Equal(t, jwt.StringList{newPub}, authOperatorClaims(t, client).SigningKeys)
}

func TestRetireSigningKeyRefusesTheLastKey(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	keys := testKeys(store)
	_, err := bootstrapSecrets(ctx, keys, prodTarget(client))
	require.NoError(t, err)
	signer, err := natsaccount.NewKeySigner(ctx, store, "operator")
	require.NoError(t, err)

	err = retireSigningKey(ctx, keys, signer.OperatorPublicKey(), prodTarget(client))

	require.Error(t, err, "pubsub-admin would have nothing left to sign with")
}

func TestRetireSigningKeyRejectsAKeyTheOperatorJWTDoesNotList(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	client := fake.NewSimpleClientset()
	keys := testKeys(store)
	_, err := bootstrapSecrets(ctx, keys, prodTarget(client))
	require.NoError(t, err)
	_, err = rotateSigningKey(ctx, keys, "operator-2", prodTarget(client))
	require.NoError(t, err)

	err = retireSigningKey(ctx, keys, "OABCDEF", prodTarget(client))

	require.Error(t, err)
}

// separateTargets models two clusters: the NATS cluster holds nats-tenant-auth,
// the Platform cluster holds nats-system-creds and the keys.
func separateTarget(natsCluster, platform *fake.Clientset) secretTarget {
	return secretTarget{
		tenantSecrets: natsCluster.CoreV1().Secrets("nats-tenant"),
		adminSecrets:  platform.CoreV1().Secrets("pubsub"),
		authName:      "nats-tenant-auth",
		credsName:     "nats-system-creds",
		separate:      true,
	}
}

func TestBootstrapSecretsWritesEachSecretToItsOwnCluster(t *testing.T) {
	// Arrange
	ctx := context.Background()
	natsCluster, platform := fake.NewSimpleClientset(), fake.NewSimpleClientset()

	// Act
	created, err := bootstrapSecrets(ctx, testKeys(natsaccount.NewMemoryKeyStore()), separateTarget(natsCluster, platform))

	// Assert
	require.NoError(t, err)
	require.True(t, created)
	_, err = natsCluster.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.NoError(t, err)
	_, err = platform.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.NoError(t, err)
	_, err = natsCluster.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.Error(t, err, "the system creds never go to the NATS cluster")
	_, err = platform.CoreV1().Secrets("nats-tenant").Get(ctx, "nats-tenant-auth", metav1.GetOptions{})
	require.Error(t, err, "the resolver preload never goes to the Platform cluster")
}

func TestBootstrapSecretsLeavesACompleteSeparateSetupAlone(t *testing.T) {
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	natsCluster, platform := fake.NewSimpleClientset(), fake.NewSimpleClientset()
	_, err := bootstrapSecrets(ctx, testKeys(store), separateTarget(natsCluster, platform))
	require.NoError(t, err)

	created, err := bootstrapSecrets(ctx, testKeys(store), separateTarget(natsCluster, platform))

	require.NoError(t, err)
	require.False(t, created)
}

func TestBootstrapSecretsFailsWhenOnlyTheNATSClusterSecretIsMissing(t *testing.T) {
	// Arrange: the NATS cluster was rebuilt; the Platform still has the creds.
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	natsCluster, platform := fake.NewSimpleClientset(), fake.NewSimpleClientset()
	_, err := bootstrapSecrets(ctx, testKeys(store), separateTarget(natsCluster, platform))
	require.NoError(t, err)
	require.NoError(t, natsCluster.CoreV1().Secrets("nats-tenant").Delete(ctx, "nats-tenant-auth", metav1.DeleteOptions{}))
	credsBefore, err := platform.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.NoError(t, err)

	// Act
	_, err = bootstrapSecrets(ctx, testKeys(store), separateTarget(natsCluster, platform))

	// Assert
	require.Error(t, err)
	credsAfter, getErr := platform.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.NoError(t, getErr)
	require.Equal(t, credsBefore.Data, credsAfter.Data, "the creds must not be replaced behind a running Platform's back")
}

func TestBootstrapSecretsFailsWhenOnlyThePlatformSecretIsMissing(t *testing.T) {
	// Arrange: the Platform lost the creds; the NATS cluster still holds the preload.
	ctx := context.Background()
	store := natsaccount.NewMemoryKeyStore()
	natsCluster, platform := fake.NewSimpleClientset(), fake.NewSimpleClientset()
	_, err := bootstrapSecrets(ctx, testKeys(store), separateTarget(natsCluster, platform))
	require.NoError(t, err)
	require.NoError(t, platform.CoreV1().Secrets("pubsub").Delete(ctx, "nats-system-creds", metav1.DeleteOptions{}))

	// Act
	_, err = bootstrapSecrets(ctx, testKeys(store), separateTarget(natsCluster, platform))

	// Assert
	require.Error(t, err)
	_, getErr := platform.CoreV1().Secrets("pubsub").Get(ctx, "nats-system-creds", metav1.GetOptions{})
	require.Error(t, getErr, "nothing is recreated")
}
