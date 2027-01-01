package e2e

import (
	"context"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kvsecret"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/kv"
	"github.com/lon9/minerva/services/orchestrator"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// kvQuotaReserver sends KVStore units straight to Project Service's real project_quotas table,
// so the migration's kind CHECK is part of the flow.
type kvQuotaReserver struct{ quotas *projectrepo.QuotaRepository }

func (r kvQuotaReserver) ReserveKVStores(ctx context.Context, projectID string, delta int) error {
	_, err := r.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindKV, delta)
	return err
}

// kvHarness is a real kube-apiserver with the real CRDs (CEL included), a Namespace bootstrapped
// by the real Environment reconciler, the real KVStoreReconciler, and KV Service over them with
// Project Service's real quota table. Only the kubelet is played by the test, which reports the
// Deployment status the Pod's readiness would produce.
type kvHarness struct {
	kube          client.Client
	service       *kv.Service
	server        *kv.Server
	operator      *kv.ServiceOperatorServer
	reconciler    *orchestrator.KVStoreReconciler
	quotas        *projectrepo.QuotaRepository
	projectID     string
	environmentID string
	namespace     string
}

func newKVHarness(t *testing.T, limits kv.Limits, authz *authztest.FakePermissionChecker) *kvHarness {
	t.Helper()
	ctx := context.Background()
	kube := startDatabaseEnvtest(t)

	pool := projectdbtest.NewPostgres(t)
	quotas := projectrepo.NewQuotaRepository(pool)
	project, err := projectrepo.NewProjectRepository(pool).Create(ctx, "p1", "creator", "org-1")
	require.NoError(t, err)

	environmentID := uuid.New().String()
	env := &paasv1beta1.Environment{
		Name: paasv1beta1.NamespaceName(environmentID),
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: project.ID, EnvironmentID: environmentID},
	}
	require.NoError(t, kube.Create(ctx, env))
	_, err = (&orchestrator.EnvironmentReconciler{Client: kube, Config: orchestratorConfig()}).
		Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(env)})
	require.NoError(t, err)

	dir := staticEnvironments{info: envensure.Info{ID: environmentID, ProjectID: project.ID, Name: "Prod"}}
	service := kv.NewService(kube, dir, kv.WithLimits(limits), kv.WithQuota(kvQuotaReserver{quotas: quotas}))
	if authz == nil {
		authz = authztest.NewAllowAllPermissionChecker()
	}
	return &kvHarness{
		kube:          kube,
		service:       service,
		server:        kv.NewServer(service, authz),
		operator:      kv.NewServiceOperatorServer(nil, kv.WithProjectDeleter(kv.NewProjectKVDeleter(kube))),
		reconciler:    &orchestrator.KVStoreReconciler{Client: kube, Config: orchestrator.Config{KVEnabled: true}},
		quotas:        quotas,
		projectID:     project.ID,
		environmentID: environmentID,
		namespace:     paasv1beta1.NamespaceName(environmentID),
	}
}

func (h *kvHarness) create(t *testing.T, name string, plan kvv1.KVPlan) (*kvv1.KVStore, error) {
	t.Helper()
	resp, err := h.server.CreateKVStore(connecttest.WithRequest(t, context.Background(), asUser(&kvv1.CreateKVStoreRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, Name: name, Plan: plan,
	})))
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (h *kvHarness) get(t *testing.T, id string) *kvv1.KVStore {
	t.Helper()
	resp, err := h.server.GetKVStore(connecttest.WithRequest(t, context.Background(), asUser(&kvv1.GetKVStoreRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id,
	})))
	require.NoError(t, err)
	return resp
}

// reconcile runs the Orchestrator's KVStoreReconciler once.
func (h *kvHarness) reconcile(t *testing.T, id string) {
	t.Helper()
	_, err := h.reconciler.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKey{Namespace: h.namespace, Name: id}})
	require.NoError(t, err)
}

// kubeletReports plays the kubelet and the Deployment controller: the Deployment's Pods are as
// many (and as ready) as its spec asks for.
func (h *kvHarness) kubeletReports(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	var dep appsv1.Deployment
	require.NoError(t, h.kube.Get(ctx, client.ObjectKey{Namespace: h.namespace, Name: id}, &dep))
	n := *dep.Spec.Replicas
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: n, UpdatedReplicas: n, ReadyReplicas: n, AvailableReplicas: n}
	require.NoError(t, h.kube.Status().Update(ctx, &dep))
}

// settle reconciles, lets the kubelet report, and reconciles again: the controller sees the
// result of the Pod change it asked for.
func (h *kvHarness) settle(t *testing.T, id string) {
	t.Helper()
	h.reconcile(t, id)
	h.reconcile(t, id)
	h.kubeletReports(t, id)
	h.reconcile(t, id)
}

func (h *kvHarness) reserved(t *testing.T) int {
	t.Helper()
	n, err := h.quotas.Reserved(context.Background(), h.projectID, projectrepo.QuotaKindKV)
	require.NoError(t, err)
	return n
}

func (h *kvHarness) secretExists(t *testing.T, name string) bool {
	t.Helper()
	err := h.kube.Get(context.Background(), client.ObjectKey{Namespace: h.namespace, Name: name}, &corev1.Secret{})
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

var nanoUnits = kv.QuotaUnits(paasv1beta1.KVStoreSpec{Plan: paasv1beta1.KVPlanNano})
var smallUnits = kv.QuotaUnits(paasv1beta1.KVStoreSpec{Plan: paasv1beta1.KVPlanSmall})

func TestKVLifecycle_createReadyStopStartResizeAndDelete(t *testing.T) {
	// Arrange
	h := newKVHarness(t, kv.DefaultLimits, nil)
	ctx := context.Background()

	// Act: create.
	created, err := h.create(t, "sessions", kvv1.KVPlan_KV_PLAN_NANO)
	require.NoError(t, err)
	id := created.GetKvStoreId()

	// Assert: the Secrets exist at once, the units are reserved, and nothing runs yet.
	require.True(t, h.secretExists(t, kvsecret.ConnSecretName(id)))
	require.True(t, h.secretExists(t, kvsecret.ServerSecretName(id)))
	require.Equal(t, nanoUnits, h.reserved(t))
	h.reconcile(t, id)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, h.get(t, id).GetStatus().GetPhase())

	// Act: the Pod becomes ready.
	h.settle(t, id)

	// Assert
	got := h.get(t, id)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, got.GetStatus().GetPhase())
	require.Equal(t, "sessions."+h.namespace+".svc", got.GetStatus().GetEndpoint().GetHost())

	// Act: stop, then start.
	_, err = h.server.StopKVStore(connecttest.WithRequest(t, ctx, asUser(&kvv1.StopKVStoreRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	require.NoError(t, err)
	h.settle(t, id)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, h.get(t, id).GetStatus().GetPhase())
	require.Equal(t, nanoUnits, h.reserved(t), "a stopped store keeps its units")
	_, err = h.server.StartKVStore(connecttest.WithRequest(t, ctx, asUser(&kvv1.StartKVStoreRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	require.NoError(t, err)
	h.settle(t, id)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, h.get(t, id).GetStatus().GetPhase())

	// Act: a plan change takes the difference in units and recreates the Pod.
	_, err = h.server.UpdateKVStore(connecttest.WithRequest(t, ctx, asUser(&kvv1.UpdateKVStoreRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id,
		Resource:   &kvv1.KVStore{Plan: kvv1.KVPlan_KV_PLAN_SMALL, Etag: h.get(t, id).GetEtag()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"plan"}},
	})))
	require.NoError(t, err)
	require.Equal(t, smallUnits, h.reserved(t))
	h.settle(t, id)
	var dep appsv1.Deployment
	require.NoError(t, h.kube.Get(ctx, client.ObjectKey{Namespace: h.namespace, Name: id}, &dep))
	require.Contains(t, dep.Spec.Template.Spec.Containers[0].Args, "256mb", "kv.small runs with maxmemory 256mb")

	// Act: delete. The finalizer lets go once the Deployment is gone.
	_, err = h.server.DeleteKVStore(connecttest.WithRequest(t, ctx, asUser(&kvv1.DeleteKVStoreRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, KvStoreId: id})))
	require.NoError(t, err)
	for range 3 {
		h.reconcile(t, id)
	}

	// Assert
	require.True(t, apierrors.IsNotFound(h.kube.Get(ctx, client.ObjectKey{Namespace: h.namespace, Name: id}, &paasv1beta1.KVStore{})))
	require.Zero(t, h.reserved(t), "deleting returns every unit")
}

func TestKVCreate_isEnforcedAgainstTheProjectLimitsAndTheRealQuotaTable(t *testing.T) {
	// Arrange
	h := newKVHarness(t, kv.Limits{MaxKVStores: 1, MaxTotalMaxmemoryMiB: 2048}, nil)
	_, err := h.create(t, "first", kvv1.KVPlan_KV_PLAN_NANO)
	require.NoError(t, err)

	// Act
	_, err = h.create(t, "second", kvv1.KVPlan_KV_PLAN_NANO)

	// Assert
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Equal(t, nanoUnits, h.reserved(t), "the refused create reserved nothing")
	var list paasv1beta1.KVStoreList
	require.NoError(t, h.kube.List(context.Background(), &list))
	require.Len(t, list.Items, 1)
}

func TestKVCreate_aCallerWithoutThePermissionCreatesNothing(t *testing.T) {
	// Arrange
	h := newKVHarness(t, kv.DefaultLimits, authztest.NewDenyAllPermissionChecker())

	// Act
	_, err := h.create(t, "sessions", kvv1.KVPlan_KV_PLAN_NANO)

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	var kvs paasv1beta1.KVStoreList
	var secrets corev1.SecretList
	require.NoError(t, h.kube.List(context.Background(), &kvs))
	require.NoError(t, h.kube.List(context.Background(), &secrets, client.InNamespace(h.namespace)))
	require.Empty(t, kvs.Items)
	for _, s := range secrets.Items {
		require.NotContains(t, s.Name, "-conn", "no connection Secret may be written for a denied caller")
	}
	require.Zero(t, h.reserved(t))
}

func TestKVProjectDeletion_removesTheStoresAndReportsProgress(t *testing.T) {
	// Arrange
	h := newKVHarness(t, kv.DefaultLimits, nil)
	ctx := context.Background()
	var ids []string
	for _, name := range []string{"a", "b"} {
		created, err := h.create(t, name, kvv1.KVPlan_KV_PLAN_NANO)
		require.NoError(t, err)
		h.settle(t, created.GetKvStoreId())
		ids = append(ids, created.GetKvStoreId())
	}
	onProjectDeleted := func() serviceoperatorv1.OnProjectDeletedResponse_Status {
		req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: h.projectID, ClusterId: "default"}
		ctx, info := connect.NewClientContext(ctx)
		info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
		info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "project-service-sa")
		info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		resp, err := h.operator.OnProjectDeleted(connecttest.WithRequest(t, ctx, req))
		require.NoError(t, err)
		return resp.GetStatus()
	}

	// Act / Assert: the first pass deletes them, and the finalizers keep them terminating.
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, onProjectDeleted())
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, onProjectDeleted(), "polling again changes nothing")

	// Act: the Orchestrator removes the Deployments, then lets go of the finalizers.
	for _, id := range ids {
		for range 3 {
			h.reconcile(t, id)
		}
	}

	// Assert
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, onProjectDeleted())
	var list paasv1beta1.KVStoreList
	require.NoError(t, h.kube.List(ctx, &list))
	require.Empty(t, list.Items)
}
