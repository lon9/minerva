package e2e

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kvsecret"
	"github.com/lon9/minerva/services/config"
	"github.com/lon9/minerva/services/kv"

	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

func (h *kvHarness) connectionSecretPassword(t *testing.T, id string) string {
	t.Helper()
	var conn corev1.Secret
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: h.namespace, Name: kvsecret.ConnSecretName(id)}, &conn))
	return string(conn.Data[kvsecret.KeyPassword])
}

func TestKVCredentials_connectionInfoReadRotateAndConfigReferences(t *testing.T) {
	// Arrange
	h := newKVHarness(t, kv.DefaultLimits, nil)
	ctx := context.Background()
	created, err := h.create(t, "sessions", kvv1.KVPlan_KV_PLAN_NANO)
	require.NoError(t, err)
	id := created.GetKvStoreId()
	initialPassword := h.connectionSecretPassword(t, id)
	info := func() (*kvv1.ConnectionInfo, error) {
		resp, err := h.server.GetConnectionInfo(connecttest.WithRequest(t, ctx, asUser(&kvv1.GetConnectionInfoRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
		if err != nil {
			return nil, err
		}
		return resp, nil
	}

	// Act / Assert: the connection info is served from creation and carries no password.
	got, err := info()
	require.NoError(t, err)
	require.Equal(t, "sessions."+h.namespace+".svc", got.GetHost())
	require.EqualValues(t, 6379, got.GetPort())
	require.Contains(t, got.GetCaCert(), "BEGIN CERTIFICATE")
	require.NotContains(t, got.GetUri(), initialPassword)

	// Act / Assert: without its Secret (not written yet, or removed) nothing is available.
	h.reconcile(t, id)
	require.NoError(t, h.kube.Delete(ctx, &corev1.Secret{Name: kvsecret.ConnSecretName(id), Namespace: h.namespace}))
	_, err = info()
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	_, err = h.server.RotateKVCredentials(connecttest.WithRequest(t, ctx, asUser(&kvv1.RotateKVCredentialsRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "a refused rotation changes nothing")
	require.Zero(t, h.getKV(t, id).Spec.CredentialsGeneration)

	// Arrange: a fresh store, so the one above can stay broken.
	created, err = h.create(t, "cache", kvv1.KVPlan_KV_PLAN_NANO)
	require.NoError(t, err)
	id = created.GetKvStoreId()
	initialPassword = h.connectionSecretPassword(t, id)
	h.settle(t, id)

	// Act: the Config service validates kv_refs against the real CRD schema and CEL.
	cfgSvc := config.NewService(h.kube, staticEnvironments{info: envensure.Info{ID: h.environmentID, ProjectID: h.projectID, Name: "Prod"}}, config.NewK8sSecretStore(h.kube))
	rev, err := cfgSvc.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, ConfigName: "app",
		KVRefs: []paasv1beta1.KVRef{{Name: "REDIS_URL", KVID: id, Key: paasv1beta1.KVKeyURI}},
	})
	require.NoError(t, err)
	_, missingErr := cfgSvc.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: h.projectID, EnvironmentID: h.environmentID, ConfigName: "other",
		KVRefs: []paasv1beta1.KVRef{{Name: "REDIS_URL", KVID: "kv-0000000099", Key: paasv1beta1.KVKeyURI}},
	})

	// Assert: a KVStore that is not in the Environment is refused.
	require.ErrorIs(t, missingErr, config.ErrInvalidArgument)

	// Act: rotate.
	rotated, err := h.server.RotateKVCredentials(connecttest.WithRequest(t, ctx, asUser(&kvv1.RotateKVCredentialsRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	require.NoError(t, err)
	read, err := h.server.ReadKVCredentials(connecttest.WithRequest(t, ctx, asUser(&kvv1.ReadKVCredentialsRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	require.NoError(t, err)

	// Assert: the new password is served, the old is gone, and the referencing revision is reported.
	require.NotEqual(t, initialPassword, read.GetPassword())
	require.Contains(t, read.GetUri(), read.GetPassword())
	require.Equal(t, []string{rev.Name}, rotated.GetReferencingConfigRevisions())

	// Assert: the Orchestrator turns the bump into a Pod restart, with the new ACL already on disk.
	h.settle(t, id)
	var dep appsv1.Deployment
	require.NoError(t, h.kube.Get(ctx, client.ObjectKey{Namespace: h.namespace, Name: id}, &dep))
	require.Equal(t, "1", dep.Spec.Template.Annotations[paasv1beta1.AnnotationKVCredentialsGeneration])
	var server corev1.Secret
	require.NoError(t, h.kube.Get(ctx, client.ObjectKey{Namespace: h.namespace, Name: kvsecret.ServerSecretName(id)}, &server))
	require.Equal(t, kvsecret.ACLFile(read.GetPassword()), server.Data[kvsecret.KeyACL])
}

func TestKVCredentials_aCallerWithoutThePermissionReadsAndChangesNothing(t *testing.T) {
	// Arrange
	h := newKVHarness(t, kv.DefaultLimits, nil)
	created, err := h.create(t, "sessions", kvv1.KVPlan_KV_PLAN_NANO)
	require.NoError(t, err)
	id := created.GetKvStoreId()
	before := h.connectionSecretPassword(t, id)
	denied := kv.NewServer(h.service, authztest.NewDenyAllPermissionChecker())
	ctx := context.Background()

	// Act
	_, readErr := denied.ReadKVCredentials(connecttest.WithRequest(t, ctx, asUser(&kvv1.ReadKVCredentialsRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	_, rotateErr := denied.RotateKVCredentials(connecttest.WithRequest(t, ctx, asUser(&kvv1.RotateKVCredentialsRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	_, infoErr := denied.GetConnectionInfo(connecttest.WithRequest(t, ctx, asUser(&kvv1.GetConnectionInfoRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(readErr))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(rotateErr))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(infoErr))
	require.Equal(t, before, h.connectionSecretPassword(t, id), "a denied rotation must not touch the password")
	require.Zero(t, h.getKV(t, id).Spec.CredentialsGeneration)
}

func (h *kvHarness) getKV(t *testing.T, id string) *paasv1beta1.KVStore {
	t.Helper()
	var out paasv1beta1.KVStore
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: h.namespace, Name: id}, &out))
	return &out
}
