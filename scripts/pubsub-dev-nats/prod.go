package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/nats-io/jwt/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"

	"github.com/lon9/minerva/pkg/natsaccount"
)

const (
	authConfFile = "auth.conf"

	// authMountDir is where deploy/helm/nats-tenant mounts the auth Secret.
	authMountDir = "/etc/nats-auth"
)

// secretTarget names where the production bootstrap writes: the Secret the
// nats-tenant chart mounts (authSecretName) and the one pubsub-admin's chart
// reads the system creds from (config.systemCredsSecretRef).
type secretTarget struct {
	tenantSecrets typedcorev1.SecretInterface
	adminSecrets  typedcorev1.SecretInterface
	authName      string
	credsName     string
	// separate is set when the two Secret stores belong to different clusters
	// (the NATS cluster and the Platform). A setup missing one half is then an
	// error, not something to rebuild: the other half is in use by a cluster
	// that this run cannot see.
	separate bool
}

// bootstrapSecrets is the production counterpart of generate: instead of
// files it creates the auth Secret (auth.conf with operator, system_account
// and resolver_preload, plus operator.jwt) and the system creds Secret. The
// resolver block stays in the chart's nats.conf. Like generate it leaves a
// finished setup alone, since the system account's keys exist nowhere else.
// The auth Secret is written last and is the completeness marker, so a run
// interrupted after the creds Secret replaces those creds on the next run.
func bootstrapSecrets(ctx context.Context, keys operatorKeys, t secretTarget) (created bool, err error) {
	_, err = t.tenantSecrets.Get(ctx, t.authName, metav1.GetOptions{})
	authExists := err == nil
	if err != nil && !apierrors.IsNotFound(err) {
		return false, fmt.Errorf("get Secret %q: %w", t.authName, err)
	}
	if t.separate {
		credsExist, err := secretExists(ctx, t.adminSecrets, t.credsName)
		if err != nil {
			return false, err
		}
		if authExists != credsExist {
			return false, halfSetupError(t, authExists)
		}
	}
	if authExists {
		return false, nil
	}
	s, err := buildSetup(ctx, keys)
	if err != nil {
		return false, err
	}

	if err := upsertSecret(ctx, t.adminSecrets, t.credsName, map[string][]byte{sysCredsFile: s.sysCreds}); err != nil {
		return false, err
	}
	auth := map[string][]byte{
		operatorJWTFile: []byte(s.operatorJWT),
		authConfFile:    []byte(authConf(s.sysPub, s.sysJWT)),
	}
	if err := upsertSecret(ctx, t.tenantSecrets, t.authName, auth); err != nil {
		return false, err
	}
	return true, nil
}

func secretExists(ctx context.Context, secrets typedcorev1.SecretInterface, name string) (bool, error) {
	_, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get Secret %q: %w", name, err)
	}
	return true, nil
}

func halfSetupError(t secretTarget, authExists bool) error {
	if authExists {
		return fmt.Errorf("the Secret %q exists in the NATS cluster but %q is missing in the Platform: the system creds cannot be recovered; "+
			"delete %q and the nats-tenant PVCs to start over (see RUNBOOK, PubSub Service)", t.authName, t.credsName, t.authName)
	}
	return fmt.Errorf("the Secret %q exists in the Platform but %q is missing in the NATS cluster: "+
		"if the NATS cluster was rebuilt or the last run was interrupted, delete %q in the Platform and run again (see RUNBOOK, PubSub Service)",
		t.credsName, t.authName, t.credsName)
}

// authConf is the part of the server conf that depends on the generated keys;
// the chart's nats.conf includes it.
func authConf(sysPub, sysJWT string) string {
	return fmt.Sprintf(`operator: %[1]s/%[2]s
system_account: %[3]s
resolver_preload {
  %[3]s: %[4]s
}
`, authMountDir, operatorJWTFile, sysPub, sysJWT)
}

func upsertSecret(ctx context.Context, secrets typedcorev1.SecretInterface, name string, data map[string][]byte) error {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name}, Data: data}
	_, err := secrets.Create(ctx, secret, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("write Secret %q: %w", name, err)
	}
	return nil
}

// rotateSigningKey adds a new operator signing key to the operator JWT in the
// auth Secret (step 1 of ADR-0107's rotation): it creates the key under newRef,
// lists it beside the existing ones and re-signs the JWT with the identity key.
// The servers must be restarted to read the new JWT; only then may pubsub-admin
// be pointed at newRef. It returns the new key's public key.
func rotateSigningKey(ctx context.Context, keys operatorKeys, newRef string, t secretTarget) (string, error) {
	if _, err := keys.signing.Get(ctx, newRef); err == nil {
		return "", fmt.Errorf("signing key %q already exists; pick a new name", newRef)
	} else if !errors.Is(err, natsaccount.ErrKeyNotFound) {
		return "", fmt.Errorf("look up signing key %q: %w", newRef, err)
	}
	claims, auth, err := readOperatorClaims(ctx, t)
	if err != nil {
		return "", err
	}
	if _, err := natsaccount.EnsureOperatorKey(ctx, keys.signing, newRef); err != nil {
		return "", err
	}
	signer, err := natsaccount.NewKeySigner(ctx, keys.signing, newRef)
	if err != nil {
		return "", err
	}
	claims.SigningKeys.Add(signer.OperatorPublicKey())
	if err := writeOperatorClaims(ctx, keys, t, claims, auth); err != nil {
		return "", err
	}
	return signer.OperatorPublicKey(), nil
}

// retireSigningKey removes a signing key from the operator JWT (step 3 of
// ADR-0107's rotation). The caller must first confirm that no ACTIVE Account is
// still signed by it (pubsub_accounts.signed_by): the servers reject an Account
// JWT whose issuer the operator JWT no longer lists. The key's Secret is left
// for the operator to delete after the servers have restarted.
func retireSigningKey(ctx context.Context, keys operatorKeys, publicKey string, t secretTarget) error {
	claims, auth, err := readOperatorClaims(ctx, t)
	if err != nil {
		return err
	}
	if !claims.SigningKeys.Contains(publicKey) {
		return fmt.Errorf("%s is not a signing key of the operator JWT", publicKey)
	}
	if len(claims.SigningKeys) == 1 {
		return fmt.Errorf("%s is the last signing key; pubsub-admin would have nothing to sign with", publicKey)
	}
	claims.SigningKeys.Remove(publicKey)
	return writeOperatorClaims(ctx, keys, t, claims, auth)
}

func readOperatorClaims(ctx context.Context, t secretTarget) (*jwt.OperatorClaims, *corev1.Secret, error) {
	auth, err := t.tenantSecrets.Get(ctx, t.authName, metav1.GetOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("get Secret %q (run the bootstrap first): %w", t.authName, err)
	}
	claims, err := jwt.DecodeOperatorClaims(string(auth.Data[operatorJWTFile]))
	if err != nil {
		return nil, nil, fmt.Errorf("decode %s of Secret %q: %w", operatorJWTFile, t.authName, err)
	}
	return claims, auth, nil
}

// writeOperatorClaims re-signs claims with the identity key and stores them as
// the auth Secret's operator JWT, leaving auth.conf as is.
func writeOperatorClaims(ctx context.Context, keys operatorKeys, t secretTarget, claims *jwt.OperatorClaims, auth *corev1.Secret) error {
	identity, err := loadKey(ctx, keys.identity, keys.identityRef)
	if err != nil {
		return err
	}
	token, err := claims.Encode(identity)
	if err != nil {
		return fmt.Errorf("encode operator jwt: %w", err)
	}
	updated := auth.DeepCopy()
	updated.Data[operatorJWTFile] = []byte(token)
	if _, err := t.tenantSecrets.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update Secret %q: %w", t.authName, err)
	}
	return nil
}
