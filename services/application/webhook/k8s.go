package webhook

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

const (
	secretNamePrefix = "webhook-"
	secretDataKey    = "secret"
	// secretBytes is the entropy of a generated secret (256 bits).
	secretBytes = 32
)

// ClusterSource is the part of kubeclient.Registry ClusterApplications needs.
type ClusterSource interface {
	Client(clusterID string) (client.Client, error)
}

// ClusterApplications finds an Application in one workload cluster.
type ClusterApplications struct {
	clusters ClusterSource
	// clusterTimeout bounds a lookup so a stalled API server cannot hold the
	// webhook request open.
	clusterTimeout time.Duration
}

// DefaultClusterTimeout is the lookup limit.
const DefaultClusterTimeout = 30 * time.Second

func NewClusterApplications(c ClusterSource) *ClusterApplications {
	return &ClusterApplications{clusters: c, clusterTimeout: DefaultClusterTimeout}
}

// FindApplication returns ErrApplicationNotFound for an unknown cluster too.
func (c *ClusterApplications) FindApplication(ctx context.Context, clusterID, applicationID string) (*paasv1beta1.Application, error) {
	cl, err := c.clusters.Client(clusterID)
	if errors.Is(err, kubeclient.ErrUnknownCluster) {
		return nil, ErrApplicationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("webhook: cluster %q: %w", clusterID, err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.clusterTimeout)
	defer cancel()
	return findByName(ctx, cl, applicationID)
}

func findByName(ctx context.Context, c client.Reader, applicationID string) (*paasv1beta1.Application, error) {
	var list paasv1beta1.ApplicationList
	if err := c.List(ctx, &list, client.MatchingFields{"metadata.name": applicationID}); err != nil {
		return nil, fmt.Errorf("webhook: find application: %w", err)
	}
	if len(list.Items) == 0 {
		return nil, ErrApplicationNotFound
	}
	return &list.Items[0], nil
}

// SecretStore keeps each Application's webhook secret in a K8s Secret in a
// platform-owned Namespace, never in the tenant's Environment Namespace. The
// raw value is kept (not a hash) because verifying a GitHub signature needs it.
type SecretStore struct {
	client    client.Client
	namespace string
}

func NewSecretStore(c client.Client, namespace string) *SecretStore {
	return &SecretStore{client: c, namespace: namespace}
}

func (s *SecretStore) key(applicationID string) client.ObjectKey {
	return client.ObjectKey{Namespace: s.namespace, Name: secretNamePrefix + applicationID}
}

// WebhookSecret returns the current secret, or ErrSecretNotFound.
func (s *SecretStore) WebhookSecret(ctx context.Context, applicationID string) ([]byte, error) {
	var secret corev1.Secret
	if err := s.client.Get(ctx, s.key(applicationID), &secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrSecretNotFound
		}
		return nil, fmt.Errorf("webhook: get secret: %w", err)
	}
	v := secret.Data[secretDataKey]
	if len(v) == 0 {
		return nil, ErrSecretNotFound
	}
	return v, nil
}

// Rotate generates a new random secret, replaces any previous one (which stops
// verifying immediately) and returns the new value. It is the only time the
// value is shown to the tenant.
func (s *SecretStore) Rotate(ctx context.Context, applicationID string) (string, error) {
	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("webhook: generate secret: %w", err)
	}
	value := base64.RawURLEncoding.EncodeToString(raw)

	var existing corev1.Secret
	err := s.client.Get(ctx, s.key(applicationID), &existing)
	switch {
	case apierrors.IsNotFound(err):
		secret := &corev1.Secret{
			Name: secretNamePrefix + applicationID, Namespace: s.namespace,
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{secretDataKey: []byte(value)},
		}
		if err := s.client.Create(ctx, secret); err != nil {
			return "", fmt.Errorf("webhook: create secret: %w", err)
		}
	case err != nil:
		return "", fmt.Errorf("webhook: get secret: %w", err)
	default:
		existing.Data = map[string][]byte{secretDataKey: []byte(value)}
		if err := s.client.Update(ctx, &existing); err != nil {
			return "", fmt.Errorf("webhook: update secret: %w", err)
		}
	}
	return value, nil
}

// Delete removes the secret; a missing one is not an error.
func (s *SecretStore) Delete(ctx context.Context, applicationID string) error {
	secret := &corev1.Secret{Name: secretNamePrefix + applicationID, Namespace: s.namespace}
	if err := s.client.Delete(ctx, secret); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("webhook: delete secret: %w", err)
	}
	return nil
}
