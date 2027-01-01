package e2e

import (
	"context"
	"os"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	storagev1 "k8s.io/api/storage/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/orchestrator"
	"github.com/lon9/minerva/services/orchestrator/orchestratortest"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// databaseQuotaReserver sends Database units straight to Project Service's real project_quotas
// table, without the gRPC hop: it is what makes the migration's kind CHECK part of this flow.
type databaseQuotaReserver struct{ quotas *projectrepo.QuotaRepository }

func (r databaseQuotaReserver) ReserveDatabases(ctx context.Context, projectID string, delta int) error {
	_, err := r.quotas.Reserve(ctx, projectID, projectrepo.QuotaKindDatabase, delta)
	return err
}

// standInCRD is a CRD that accepts any spec and status, standing in for the CloudNativePG CRDs
// the repository does not vendor.
func standInCRD(gvk schema.GroupVersionKind, plural string, withStatus bool) *apiextensionsv1.CustomResourceDefinition {
	version := apiextensionsv1.CustomResourceDefinitionVersion{
		Name: gvk.Version, Served: true, Storage: true,
		Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
			Type: "object", XPreserveUnknownFields: new(true),
		}},
	}
	if withStatus {
		version.Subresources = &apiextensionsv1.CustomResourceSubresources{Status: &apiextensionsv1.CustomResourceSubresourceStatus{}}
	}
	return &apiextensionsv1.CustomResourceDefinition{
		Name: plural + "." + gvk.Group,
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    gvk.Group,
			Names:    apiextensionsv1.CustomResourceDefinitionNames{Kind: gvk.Kind, ListKind: gvk.Kind + "List", Plural: plural, Singular: plural},
			Scope:    apiextensionsv1.NamespaceScoped,
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{version},
		},
	}
}

func startDatabaseEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; fetch with setup-envtest")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths: []string{"../config/crd/bases"},
		CRDs: []*apiextensionsv1.CustomResourceDefinition{
			standInCRD(orchestrator.DatabaseClusterGVK, "clusters", true),
			standInCRD(orchestrator.DatabaseScheduledBackupGVK, "scheduledbackups", false),
		},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	// The Orchestrator readies no Environment in a cluster without the isolation policies (IMP-13).
	orchestratortest.InstallIsolationPolicies(t, c, orchestrator.IsolationPolicies)
	return c
}

// databaseHarness is a real kube-apiserver with the real CRDs (CEL included), a Namespace
// bootstrapped by the real Environment reconciler, the real DatabaseReconciler, and Database
// Service over them with Project Service's real quota table. Only CloudNativePG itself is played
// by the test, which writes the Cluster status the operator would.
type databaseHarness struct {
	kube          client.Client
	server        *database.Server
	operator      *database.ServiceOperatorServer
	reconciler    *orchestrator.DatabaseReconciler
	quotas        *projectrepo.QuotaRepository
	projectID     string
	environmentID string
	namespace     string
}

func newDatabaseHarness(t *testing.T, limits database.Limits) *databaseHarness {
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
	envReconciler := &orchestrator.EnvironmentReconciler{Client: kube, Config: orchestratorConfig()}
	_, err = envReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(env)})
	require.NoError(t, err)

	dir := staticEnvironments{info: envensure.Info{ID: environmentID, ProjectID: project.ID, Name: "Prod"}}
	service := database.NewService(kube, dir, database.WithLimits(limits), database.WithQuota(databaseQuotaReserver{quotas: quotas}))
	return &databaseHarness{
		kube:          kube,
		server:        database.NewServer(service, authztest.NewAllowAllPermissionChecker()),
		operator:      database.NewServiceOperatorServer(nil, database.WithProjectDeleter(database.NewProjectDatabaseDeleter(kube))),
		reconciler:    &orchestrator.DatabaseReconciler{Client: kube, Config: orchestrator.Config{}},
		quotas:        quotas,
		projectID:     project.ID,
		environmentID: environmentID,
		namespace:     paasv1beta1.NamespaceName(environmentID),
	}
}

func asUser[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func (h *databaseHarness) create(t *testing.T, name string, mutate ...func(*databasev1.CreateDatabaseRequest)) (*databasev1.Database, error) {
	t.Helper()
	req := &databasev1.CreateDatabaseRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, Name: name,
		Plan: databasev1.DatabasePlan_DATABASE_PLAN_SMALL, StorageGb: 20,
	}
	for _, m := range mutate {
		m(req)
	}
	resp, err := h.server.CreateDatabase(connecttest.WithRequest(t, context.Background(), asUser(req)))
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (h *databaseHarness) get(t *testing.T, id string) *databasev1.Database {
	t.Helper()
	resp, err := h.server.GetDatabase(connecttest.WithRequest(t, context.Background(), asUser(&databasev1.GetDatabaseRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id,
	})))
	require.NoError(t, err)
	return resp
}

// reconcileDatabase runs the Orchestrator's DatabaseReconciler once.
func (h *databaseHarness) reconcileDatabase(t *testing.T, id string) {
	t.Helper()
	_, err := h.reconciler.Reconcile(context.Background(), reconcile.Request{Namespace: h.namespace, Name: id})
	require.NoError(t, err)
}

func (h *databaseHarness) cluster(t *testing.T, id string) *unstructured.Unstructured {
	t.Helper()
	cluster := &unstructured.Unstructured{}
	cluster.SetGroupVersionKind(orchestrator.DatabaseClusterGVK)
	require.NoError(t, h.kube.Get(context.Background(), client.ObjectKey{Namespace: h.namespace, Name: id}, cluster))
	return cluster
}

// operatorReports plays CloudNativePG: it writes the status the operator would publish.
func (h *databaseHarness) operatorReports(t *testing.T, id string, status map[string]any) {
	t.Helper()
	cluster := h.cluster(t, id)
	require.NoError(t, unstructured.SetNestedMap(cluster.Object, status, "status"))
	require.NoError(t, h.kube.Status().Update(context.Background(), cluster))
}

func healthyCluster(ready int64) map[string]any {
	return map[string]any{"phase": "Cluster in healthy state", "readyInstances": ready, "instances": ready}
}

func hibernatedCluster() map[string]any {
	return map[string]any{
		"phase": "Cluster in healthy state", "readyInstances": int64(0),
		"conditions": []any{map[string]any{"type": "cnpg.io/hibernation", "status": "True"}},
	}
}

// smallPlanUnits is what one Database created by databaseHarness.create (the small plan, no HA)
// weighs against the cluster's capacity.
var smallPlanUnits = database.QuotaUnits(paasv1beta1.DatabaseSpec{Plan: paasv1beta1.DatabasePlanSmall})

func (h *databaseHarness) reserved(t *testing.T) int {
	t.Helper()
	n, err := h.quotas.Reserved(context.Background(), h.projectID, projectrepo.QuotaKindDatabase)
	require.NoError(t, err)
	return n
}

func TestDatabaseLifecycle_createReadyStopStartGrowAndDelete(t *testing.T) {
	// Arrange
	h := newDatabaseHarness(t, database.DefaultLimits)
	ctx := context.Background()

	// Act: create. The Database exists at once; nothing has reconciled it yet.
	created, err := h.create(t, "orders-db")
	require.NoError(t, err)
	id := created.GetDatabaseId()

	// Assert
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, created.GetStatus().GetPhase())
	require.True(t, created.GetDeletionProtection(), "protected unless asked otherwise")
	require.Equal(t, smallPlanUnits, h.reserved(t), "the plan's weight of the cluster's capacity is reserved in the real quota table")

	// Act: the Orchestrator creates the CloudNativePG Cluster.
	h.reconcileDatabase(t, id)

	// Assert
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, h.get(t, id).GetStatus().GetPhase())

	// Act: CloudNativePG reports a healthy instance.
	h.operatorReports(t, id, healthyCluster(1))
	h.reconcileDatabase(t, id)

	// Assert
	ready := h.get(t, id)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, ready.GetStatus().GetPhase())
	require.Equal(t, id+"-rw."+h.namespace+".svc", ready.GetStatus().GetEndpoint().GetHost())
	require.EqualValues(t, 5432, ready.GetStatus().GetEndpoint().GetPort())

	// Act: stop. The Cluster is told to hibernate, then reports it.
	_, err = h.server.StopDatabase(connecttest.WithRequest(t, ctx, asUser(&databasev1.StopDatabaseRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id})))
	require.NoError(t, err)
	h.reconcileDatabase(t, id)
	require.Equal(t, "on", h.cluster(t, id).GetAnnotations()["cnpg.io/hibernation"])
	require.Equal(t, "Stopping", h.get(t, id).GetStatus().GetReason())
	h.operatorReports(t, id, hibernatedCluster())
	h.reconcileDatabase(t, id)

	// Assert
	stopped := h.get(t, id)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, stopped.GetStatus().GetPhase())
	require.True(t, stopped.GetSuspended())

	// Act: start again.
	_, err = h.server.StartDatabase(connecttest.WithRequest(t, ctx, asUser(&databasev1.StartDatabaseRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id})))
	require.NoError(t, err)
	h.reconcileDatabase(t, id)
	require.Equal(t, "off", h.cluster(t, id).GetAnnotations()["cnpg.io/hibernation"])
	h.operatorReports(t, id, healthyCluster(1))
	h.reconcileDatabase(t, id)

	// Assert
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, h.get(t, id).GetStatus().GetPhase())

	// Act: grow the volume. The test cluster has no StorageClass, so there is nothing to grow it with.
	grow := func() error {
		_, err := h.server.UpdateDatabase(connecttest.WithRequest(t, ctx, asUser(&databasev1.UpdateDatabaseRequest{
			ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id,
			Resource:   &databasev1.Database{StorageGb: 50, Etag: h.get(t, id).GetEtag()},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"storage_gb"}},
		})))
		return err
	}
	err = grow()

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err), "refused up front instead of leaving PVCs stuck")

	// Act: a class that allows expansion makes it possible; the real CRD's CEL accepts the growth.
	require.NoError(t, h.kube.Create(ctx, &storagev1.StorageClass{
		Name: "expandable", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"},
		Provisioner:          "example.test/provisioner",
		AllowVolumeExpansion: new(true),
	}))
	require.NoError(t, grow())
	h.reconcileDatabase(t, id)

	// Assert: the Cluster asks for the bigger volume.
	size, _, _ := unstructured.NestedString(h.cluster(t, id).Object, "spec", "storage", "size")
	require.Equal(t, "50Gi", size)
	require.EqualValues(t, 50, h.get(t, id).GetStorageGb())

	// Act: delete is refused while protected, allowed once the owner turns protection off.
	deleteDatabase := func() error {
		_, err := h.server.DeleteDatabase(connecttest.WithRequest(t, ctx, asUser(&databasev1.DeleteDatabaseRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id})))
		return err
	}
	protectedErr := deleteDatabase()

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(protectedErr))
	require.Equal(t, smallPlanUnits, h.reserved(t))

	// Act
	_, err = h.server.UpdateDatabase(connecttest.WithRequest(t, ctx, asUser(&databasev1.UpdateDatabaseRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id,
		Resource:   &databasev1.Database{DeletionProtection: false, Etag: h.get(t, id).GetEtag()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deletion_protection"}},
	})))
	require.NoError(t, err)
	require.NoError(t, deleteDatabase())

	// Assert: the finalizer holds the Database until the Orchestrator has removed the Cluster.
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, h.get(t, id).GetStatus().GetPhase())
	require.Zero(t, h.reserved(t), "the unit goes back as soon as the delete is accepted")
	h.reconcileDatabase(t, id)
	h.reconcileDatabase(t, id)
	_, err = h.server.GetDatabase(connecttest.WithRequest(t, ctx, asUser(&databasev1.GetDatabaseRequest{ProjectId: h.projectID, EnvironmentId: h.environmentID, DatabaseId: id})))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}

func TestDatabaseCreate_isEnforcedAgainstTheProjectLimitsAndTheRealQuotaTable(t *testing.T) {
	// Arrange: two Databases per Project.
	h := newDatabaseHarness(t, database.Limits{MaxDatabases: 2, MaxTotalStorageGB: 100, MaxHighAvailability: 1})
	_, err := h.create(t, "a")
	require.NoError(t, err)
	_, err = h.create(t, "b")
	require.NoError(t, err)

	// Act
	_, third := h.create(t, "c")
	_, duplicate := h.create(t, "a")
	_, ha := h.create(t, "d", func(r *databasev1.CreateDatabaseRequest) { r.HighAvailability = true })

	// Assert
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(third))
	require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(duplicate))
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(ha), "refused by the count before the HA count is even looked at")
	require.Equal(t, 2*smallPlanUnits, h.reserved(t), "refused creates reserve nothing")
}

func TestDatabaseCreate_aCallerWithoutThePermissionCreatesNothing(t *testing.T) {
	// Arrange
	h := newDatabaseHarness(t, database.DefaultLimits)
	service := database.NewService(h.kube, staticEnvironments{info: envensure.Info{ID: h.environmentID, ProjectID: h.projectID, Name: "Prod"}})
	denied := database.NewServer(service, authztest.NewDenyAllPermissionChecker())

	// Act
	_, err := denied.CreateDatabase(connecttest.WithRequest(t, context.Background(), asUser(&databasev1.CreateDatabaseRequest{
		ProjectId: h.projectID, EnvironmentId: h.environmentID, Name: "orders-db",
		Plan: databasev1.DatabasePlan_DATABASE_PLAN_SMALL, StorageGb: 20,
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	var list paasv1beta1.DatabaseList
	require.NoError(t, h.kube.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

func TestDatabaseProjectDeletion_removesProtectedDatabasesAndReportsProgress(t *testing.T) {
	// Arrange: two protected Databases, one of them hibernated.
	h := newDatabaseHarness(t, database.DefaultLimits)
	ctx := context.Background()
	var ids []string
	for _, name := range []string{"a", "b"} {
		created, err := h.create(t, name)
		require.NoError(t, err)
		h.reconcileDatabase(t, created.GetDatabaseId())
		ids = append(ids, created.GetDatabaseId())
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

	// Act: the Orchestrator removes the Clusters, then the finalizers.
	for _, id := range ids {
		h.reconcileDatabase(t, id)
		h.reconcileDatabase(t, id)
	}

	// Assert
	require.Equal(t, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, onProjectDeleted())
	var list paasv1beta1.DatabaseList
	require.NoError(t, h.kube.List(ctx, &list))
	require.Empty(t, list.Items)
}
