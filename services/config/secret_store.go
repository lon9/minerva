package config

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SecretRef names one stored secret.
type SecretRef struct {
	Namespace string
	Name      string
}

// StoredSecret is what List reports about a stored secret: where it lives and
// when it was written, never its values.
type StoredSecret struct {
	Ref       SecretRef
	CreatedAt time.Time
}

// SecretStore holds the secret values of config revisions (ADR-0078). It is
// write-only by design: there is no read, so no code path can return a secret
// value. The v1 implementation is a K8s Secret; a different backend replaces it
// by implementing this interface.
type SecretStore interface {
	// Put stores values under ref and never overwrites: a taken name is ErrSecretExists.
	Put(ctx context.Context, ref SecretRef, values map[string]string) error
	// Delete removes the secret; one that is already gone is not an error.
	Delete(ctx context.Context, ref SecretRef) error
	// List reports the secrets this service wrote in one Namespace, without their values, so
	// the ones no ConfigRevision references any more can be collected. It is per Namespace
	// because config-admin may list Secrets only in Environment Namespaces (IMP-14).
	List(ctx context.Context, namespace string) ([]StoredSecret, error)
}

// managedByLabel marks the Secrets this service owns.
const (
	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "config-admin"
)

// K8sSecretStore keeps secrets as immutable K8s Secrets. etcd encryption at
// rest is a required deployment precondition (ADR-0078, ADR-0082).
type K8sSecretStore struct {
	client client.Client
}

var _ SecretStore = (*K8sSecretStore)(nil)

// NewK8sSecretStore wires a K8sSecretStore over a Kubernetes client.
func NewK8sSecretStore(c client.Client) *K8sSecretStore {
	return &K8sSecretStore{client: c}
}

// Put creates an immutable Opaque Secret.
func (s *K8sSecretStore) Put(ctx context.Context, ref SecretRef, values map[string]string) error {
	immutable := true
	secret := &corev1.Secret{
		Name: ref.Name, Namespace: ref.Namespace,
		Labels:     map[string]string{managedByLabel: managedByValue},
		Type:       corev1.SecretTypeOpaque,
		Immutable:  &immutable,
		StringData: values,
	}
	err := s.client.Create(ctx, secret)
	if apierrors.IsAlreadyExists(err) {
		return ErrSecretExists
	}
	if err != nil {
		return fmt.Errorf("config: create secret %s/%s: %w", ref.Namespace, ref.Name, err)
	}
	return nil
}

// Delete removes the Secret.
func (s *K8sSecretStore) Delete(ctx context.Context, ref SecretRef) error {
	err := s.client.Delete(ctx, &corev1.Secret{Name: ref.Name, Namespace: ref.Namespace})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("config: delete secret %s/%s: %w", ref.Namespace, ref.Name, err)
	}
	return nil
}

// List reports the Secrets labelled as managed by this service in namespace.
func (s *K8sSecretStore) List(ctx context.Context, namespace string) ([]StoredSecret, error) {
	var secrets corev1.SecretList
	if err := s.client.List(ctx, &secrets, client.InNamespace(namespace), client.MatchingLabels{managedByLabel: managedByValue}); err != nil {
		return nil, fmt.Errorf("config: list managed secrets in %s: %w", namespace, err)
	}
	out := make([]StoredSecret, 0, len(secrets.Items))
	for i := range secrets.Items {
		secret := &secrets.Items[i]
		out = append(out, StoredSecret{
			Ref:       SecretRef{Namespace: secret.Namespace, Name: secret.Name},
			CreatedAt: secret.CreationTimestamp.Time,
		})
	}
	return out, nil
}
