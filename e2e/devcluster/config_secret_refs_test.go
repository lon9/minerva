package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/config"
)

// configSecretLabels selects the Secrets written by the Config service's K8sSecretStore.
var configSecretLabels = client.MatchingLabels{"app.kubernetes.io/managed-by": "config-admin"}

// staticSecrets stands in for the Secret Service: this test is about what the apiserver stores.
type staticSecrets struct{ value string }

func (s staticSecrets) AccessSecretVersion(context.Context, string, string, string, int32) ([]byte, error) {
	return []byte(s.value), nil
}

// ADR-0153 on a real apiserver: the ConfigRevision CRD keeps the references, and the values they
// resolved to live only in the K8s Secret.
func TestCreateConfigRevision_RealApiserverStoresSecretRefs(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := c.ctrl.List(ctx, &paasv1beta1.ConfigRevisionList{}, client.Limit(1)); err != nil {
		t.Skipf("ConfigRevision CRD is not installed: %v", err)
	}

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := config.NewService(c.ctrl, dir, config.NewK8sSecretStore(c.ctrl), config.WithSecretAccessor(staticSecrets{value: "s3cret"}))
	t.Cleanup(func() {
		ctx := context.Background()
		_ = c.ctrl.DeleteAllOf(ctx, &paasv1beta1.ConfigRevision{}, client.InNamespace(namespace))
		_ = c.ctrl.DeleteAllOf(ctx, &corev1.Secret{}, client.InNamespace(namespace), configSecretLabels)
	})
	refs := []paasv1beta1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: 3}}

	// Act
	created, err := svc.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ConfigName: "app-config",
		Data: map[string]string{"LOG_LEVEL": "info"}, SecretRefs: refs, Authorization: "Bearer test",
	})
	require.NoError(t, err)

	// Assert
	got, err := svc.GetConfigRevision(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.Equal(t, refs, got.Spec.SecretRefs)
	require.NotContains(t, got.Spec.Data, "API_KEY")
	var secret corev1.Secret
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKey{Namespace: namespace, Name: got.Spec.SecretName}, &secret))
	require.Equal(t, "s3cret", string(secret.Data["API_KEY"]))
}
