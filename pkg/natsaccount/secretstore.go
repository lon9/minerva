package natsaccount

import (
	"bytes"
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	secretSeedKey      = "seed"
	managedByLabel     = "app.kubernetes.io/managed-by"
	managedByPubSubVal = "pubsub-admin"
)

// SecretKeyStore is the KeyStore that keeps one seed per Kubernetes Secret
// (name = ref, data key "seed"), in the namespace of the SecretInterface it is
// given. Per-seed Secrets keep every object small and let RBAC and deletion
// work per Account.
type SecretKeyStore struct {
	secrets corev1client.SecretInterface
}

var _ KeyStore = (*SecretKeyStore)(nil)

// NewSecretKeyStore returns a SecretKeyStore over secrets, e.g.
// clientset.CoreV1().Secrets("pubsub").
func NewSecretKeyStore(secrets corev1client.SecretInterface) *SecretKeyStore {
	return &SecretKeyStore{secrets: secrets}
}

// Get implements KeyStore.
func (s *SecretKeyStore) Get(ctx context.Context, ref string) ([]byte, error) {
	secret, err := s.secrets.Get(ctx, ref, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrKeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("natsaccount: get secret %q: %w", ref, err)
	}
	seed, ok := secret.Data[secretSeedKey]
	if !ok {
		return nil, fmt.Errorf("natsaccount: secret %q has no %q entry", ref, secretSeedKey)
	}
	return seed, nil
}

// Put implements KeyStore. It only ever creates: an existing Secret with the
// same seed is accepted, one with a different seed is ErrKeyExists.
func (s *SecretKeyStore) Put(ctx context.Context, ref string, seed []byte) error {
	_, err := s.secrets.Create(ctx, &corev1.Secret{
		Name: ref, Labels: map[string]string{managedByLabel: managedByPubSubVal},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{secretSeedKey: seed},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		existing, getErr := s.Get(ctx, ref)
		if getErr != nil {
			return getErr
		}
		if !bytes.Equal(existing, seed) {
			return ErrKeyExists
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("natsaccount: create secret %q: %w", ref, err)
	}
	return nil
}

// Delete implements KeyStore.
func (s *SecretKeyStore) Delete(ctx context.Context, ref string) error {
	err := s.secrets.Delete(ctx, ref, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("natsaccount: delete secret %q: %w", ref, err)
	}
	return nil
}
