package devcluster

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/kvsecret"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/kv"
	"github.com/lon9/minerva/services/orchestrator"
)

const (
	kvReadyWait = 4 * time.Minute
	kvPoll      = 2 * time.Second
	// kvCA is where the Pod mounts the CA that signed its serving certificate.
	kvCA = "/etc/valkey/ca.crt"
)

// requireKVInfra skips unless the KVStore CRD is installed (the paas-crds chart, or
// `kubectl apply -f deploy/helm/paas-crds/templates/paas.dev_kvstores.yaml`).
func (c *cluster) requireKVInfra(ctx context.Context, t *testing.T) {
	t.Helper()
	if err := c.ctrl.List(ctx, &paasv1beta1.KVStoreList{}, client.Limit(1)); err != nil {
		t.Skipf("KVStore CRD (kvstores.paas.dev) is not installed: %v", err)
	}
}

func (c *cluster) kvConfig() orchestrator.Config {
	cfg := c.config
	cfg.KVEnabled = true
	return cfg
}

// driveKV runs the real KVStoreReconciler (and re-reconciles the Environment, as its KVStore
// watch would) until check passes.
func (c *cluster) driveKV(ctx context.Context, t *testing.T, envName string, key client.ObjectKey, check func(*paasv1beta1.KVStore) bool) *paasv1beta1.KVStore {
	t.Helper()
	cfg := c.kvConfig()
	kvRec := &orchestrator.KVStoreReconciler{Client: c.ctrl, Config: cfg}
	envRec := &orchestrator.EnvironmentReconciler{Client: c.ctrl, Config: cfg}
	var (
		store paasv1beta1.KVStore
		last  paasv1beta1.KVPhase
	)
	require.Eventually(t, func() bool {
		_, _ = envRec.Reconcile(ctx, ctrl.Request{Name: envName})
		if _, err := kvRec.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Logf("reconcile kvstore: %v", err)
			return false
		}
		if err := c.ctrl.Get(ctx, key, &store); err != nil {
			return false
		}
		if store.Status.Phase != last {
			last = store.Status.Phase
			t.Logf("kvstore %s phase=%q conditions=%v", key.Name, last, store.Status.Conditions)
		}
		return check(&store)
	}, kvReadyWait, kvPoll, "kvstore %s never reached the wanted state", key.Name)
	return &store
}

// valkeyCLI runs valkey-cli in the KVStore's Pod over TLS as the given user.
func (c *cluster) valkeyCLI(ctx context.Context, t *testing.T, namespace, kvID, user, password string, args ...string) (string, error) {
	t.Helper()
	var pods corev1.PodList
	require.NoError(t, c.ctrl.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelKVID: kvID}))
	require.Len(t, pods.Items, 1, "exactly one Pod runs the KVStore")
	cmd := []string{"valkey-cli", "--tls", "--cacert", kvCA, "--user", user, "--pass", password, "--no-auth-warning"}
	return c.execOutput(ctx, namespace, pods.Items[0].Name, "valkey", append(cmd, args...)...)
}

// TestKV_AdminServiceAndReconcilerRunAValkeyOnTheRealCluster drives kv-admin's Service and the
// Orchestrator's KVStoreReconciler against the dev cluster: create, ready, connect over TLS, deny
// the default user and @admin commands, stop, start, plan change, delete (Secrets go with it).
func TestKV_AdminServiceAndReconcilerRunAValkeyOnTheRealCluster(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	c := connectCluster(t)
	c.requireKVInfra(ctx, t)
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	svc := kv.NewService(c.ctrl, echoDirectory{})

	// Create through the admin service: the Secrets and the KVStore.
	created, err := svc.CreateKVStore(ctx, kv.CreateInput{ProjectID: projectID, EnvironmentID: environmentID, Name: "e2e", Plan: paasv1beta1.KVPlanNano})
	require.NoError(t, err)
	key := client.ObjectKeyFromObject(created)
	t.Cleanup(func() {
		bg := context.Background()
		_ = svc.DeleteKVStore(bg, projectID, environmentID, created.Name)
		rec := &orchestrator.KVStoreReconciler{Client: c.ctrl, Config: c.kvConfig()}
		require.Eventually(t, func() bool {
			_, _ = rec.Reconcile(bg, ctrl.Request{NamespacedName: key})
			return apierrors.IsNotFound(c.ctrl.Get(bg, key, &paasv1beta1.KVStore{}))
		}, 2*time.Minute, kvPoll)
	})

	var conn corev1.Secret
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKey{Namespace: namespace, Name: kvsecret.ConnSecretName(created.Name)}, &conn))
	password := string(conn.Data[kvsecret.KeyPassword])
	require.NotEmpty(t, password)
	require.Len(t, conn.OwnerReferences, 1, "the KVStore owns its connection Secret")
	require.Equal(t, created.UID, conn.OwnerReferences[0].UID, "with the real UID the API server assigned")

	// Ready, reachable over TLS as app.
	ready := c.driveKV(ctx, t, namespace, key, func(k *paasv1beta1.KVStore) bool {
		return k.Status.Phase == paasv1beta1.KVPhaseReady && k.Status.ObservedGeneration == k.Generation
	})
	require.NotNil(t, ready.Status.Endpoint)
	out, err := c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "PING")
	require.NoError(t, err)
	require.Equal(t, "PONG", out)
	_, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "SET", "k", "v")
	require.NoError(t, err)
	out, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "GET", "k")
	require.NoError(t, err)
	require.Equal(t, "v", out)

	// The default user is off, and app cannot run @admin commands.
	out, err = c.valkeyCLI(ctx, t, namespace, created.Name, "default", "", "PING")
	require.True(t, err != nil || strings.Contains(out, "WRONGPASS") || strings.Contains(out, "NOAUTH"), "default user must not log in: %q %v", out, err)
	out, _ = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "CONFIG", "GET", "maxmemory")
	require.Contains(t, out, "NOPERM", "CONFIG is @admin and refused to app")

	// Stop empties the store; start brings it back, empty.
	_, err = svc.StopKVStore(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	c.driveKV(ctx, t, namespace, key, func(k *paasv1beta1.KVStore) bool { return k.Status.Phase == paasv1beta1.KVPhaseStopped })
	_, err = svc.StartKVStore(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	c.driveKV(ctx, t, namespace, key, func(k *paasv1beta1.KVStore) bool {
		return k.Status.Phase == paasv1beta1.KVPhaseReady && k.Status.ObservedGeneration == k.Generation
	})
	out, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "GET", "k")
	require.NoError(t, err)
	require.Empty(t, out, "persistence is NONE: the key is gone after stop/start")

	// Connection info carries no password; ReadKVCredentials returns the one the Pod accepts.
	info, err := svc.GetConnectionInfo(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.NotContains(t, info.URI, password)
	require.Equal(t, kvsecret.Store{ID: created.Name, Name: "e2e", Namespace: namespace}.Host(), info.Host)
	creds, err := svc.ReadKVCredentials(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.Equal(t, password, creds.Password)

	// Rotation restarts the Pod: the new password works, the old one is refused, the data is gone.
	_, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "SET", "k", "v")
	require.NoError(t, err)
	var podsBefore corev1.PodList
	require.NoError(t, c.ctrl.List(ctx, &podsBefore, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelKVID: created.Name}))
	require.Len(t, podsBefore.Items, 1)
	require.NoError(t, svc.RotateKVCredentials(ctx, projectID, environmentID, created.Name))
	c.driveKV(ctx, t, namespace, key, func(k *paasv1beta1.KVStore) bool {
		return k.Spec.CredentialsGeneration == 1 && k.Status.Phase == paasv1beta1.KVPhaseReady && k.Status.ObservedGeneration == k.Generation
	})
	rotated, err := svc.ReadKVCredentials(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.NotEqual(t, password, rotated.Password)
	require.Eventually(t, func() bool {
		var pods corev1.PodList
		if err := c.ctrl.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelKVID: created.Name}); err != nil || len(pods.Items) != 1 {
			return false
		}
		pod := pods.Items[0]
		ready := false
		for _, cond := range pod.Status.Conditions {
			ready = ready || (cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue)
		}
		return pod.UID != podsBefore.Items[0].UID && ready
	}, kvReadyWait, kvPoll, "the Pod must be replaced (and ready) so it reads the new ACL file")
	out, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, rotated.Password, "GET", "k")
	require.NoError(t, err)
	require.Empty(t, out, "rotation restarts the Pod, which empties the store")
	// valkey-cli keeps the connection after a failed AUTH, so the PING answers NOAUTH.
	out, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "PING")
	require.True(t, err != nil || strings.Contains(out, "WRONGPASS") || strings.Contains(out, "NOAUTH"), "the old password is refused: %q %v", out, err)
	password = rotated.Password

	// A plan change recreates the Pod and reaches Ready again with the larger memory.
	stored, err := svc.GetKVStore(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	_, err = svc.UpdateKVStore(ctx, kv.UpdateInput{
		ProjectID: projectID, EnvironmentID: environmentID, KVID: created.Name,
		Resource:   &kvv1.KVStore{Etag: etag.FromResourceVersion(stored.ResourceVersion), Plan: kvv1.KVPlan_KV_PLAN_SMALL},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"plan"}},
	})
	require.NoError(t, err)
	c.driveKV(ctx, t, namespace, key, func(k *paasv1beta1.KVStore) bool {
		return k.Spec.Plan == paasv1beta1.KVPlanSmall && k.Status.Phase == paasv1beta1.KVPhaseReady && k.Status.ObservedGeneration == k.Generation
	})
	out, err = c.valkeyCLI(ctx, t, namespace, created.Name, kvsecret.UserName, password, "INFO", "memory")
	require.NoError(t, err)
	require.Contains(t, out, "maxmemory:268435456", "kv.small runs with maxmemory 256 MiB")

	// Delete: the finalizer waits for the Pod, then the KVStore and its owned Secrets go.
	require.NoError(t, svc.DeleteKVStore(ctx, projectID, environmentID, created.Name))
	rec := &orchestrator.KVStoreReconciler{Client: c.ctrl, Config: c.kvConfig()}
	require.Eventually(t, func() bool {
		_, _ = rec.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		return apierrors.IsNotFound(c.ctrl.Get(ctx, key, &paasv1beta1.KVStore{}))
	}, 2*time.Minute, kvPoll, "the KVStore must disappear once its Pod is gone")
	require.Eventually(t, func() bool {
		for _, name := range []string{kvsecret.ConnSecretName(created.Name), kvsecret.ServerSecretName(created.Name)} {
			err := c.ctrl.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &corev1.Secret{})
			if !apierrors.IsNotFound(err) {
				return false
			}
		}
		return true
	}, time.Minute, kvPoll, "garbage collection removes the Secrets the KVStore owned")
}
