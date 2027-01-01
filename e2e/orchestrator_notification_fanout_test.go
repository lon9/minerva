package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	notificationdbtest "github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/notification"
	"github.com/lon9/minerva/services/orchestrator"
)

const (
	// The Orchestrator publishes every rollout, Function and Database event, so its
	// authenticated name is the source_service and the fan-out key derives from it.
	orchestratorNotificationSource    = "orchestrator"
	orchestratorNotificationProjectID = "00000000-0000-4000-8000-0000000000e1"
	orchestratorNotificationTactician = "00000000-0000-4000-8000-0000000000e2"
	orchestratorNotificationScout     = "00000000-0000-4000-8000-0000000000e3"
	orchestratorNotificationOutsider  = "00000000-0000-4000-8000-0000000000e4"
	orchestratorDatabaseNamespace     = "env-e1"
	orchestratorDatabaseName          = "db-fanout"
	orchestratorKVName                = "kv-fanout"
)

// orchestratorFanout is the real IAM + notification stack an Orchestrator event travels through.
type orchestratorFanout struct {
	sender *platformevents.Client
	// settle flushes the sender and resolves the queued fan-out.
	settle func()
	// listFor is what a recipient sees.
	listFor func(recipientID string) []notificationrepo.EventWithRead
}

func startOrchestratorFanout(t *testing.T) orchestratorFanout {
	t.Helper()
	ctx := context.Background()
	h := startPlatformStatusHarness(t)

	// IAM side: real Postgres + Authz, with the catalog that declares the Orchestrator's key.
	iamPool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(iamPool)
	roleRepo := repo.NewRoleRepository(iamPool)
	bindingRepo := repo.NewRoleBindingRepository(iamPool)
	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "application", application.PermissionSpecs, nil); err != nil {
		t.Fatalf("register application catalog: %v", err)
	}
	bind := func(userID, roleName string) {
		role, err := catalog.GetRoleByName(ctx, roleName)
		if err != nil {
			t.Fatalf("get role %s: %v", roleName, err)
		}
		if _, err := bindingRepo.Create(ctx, rbac.RoleBinding{
			ProjectID: orchestratorNotificationProjectID,
			Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: userID},
			RoleID:    role.ID,
		}); err != nil {
			t.Fatalf("bind %s as %s: %v", userID, roleName, err)
		}
	}
	bind(orchestratorNotificationTactician, "tactician")
	bind(orchestratorNotificationScout, "scout")

	authzSvc := iamauthz.NewService(bindingRepo, repo.NewGroupRepository(iamPool), roleRepo, permRepo,
		iamauthz.WithEffectivePermissionsCache(cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))))
	resolver := notification.NewRecipientResolver(
		roleBindingsFromRepo{bindings: bindingRepo}, noGroupMembers{}, nil,
		inProcessPrincipalsChecker{server: iamauthz.NewGRPCServer(authzSvc)}, nil)

	// Notification side: the real ingest path with fan-out switched on.
	notificationPool := notificationdbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(notificationPool)
	fanOut := notification.NewFanOutService(resolver, notificationrepo.NewRecipientRepository(notificationPool), events, nil)
	ingestAddr, drainFanOut := startNotificationIngestWithFanOut(t, h, events, fanOut)

	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken
	trustedID, clientID, clientSecret := h.createServiceAccount(t, "notification-e2e-orchestrator")
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: trustedID, ServiceName: orchestratorNotificationSource,
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	sender, err := platformevents.Dial(ingestAddr, platformevents.Config{
		SourceService:  orchestratorNotificationSource,
		FlushInterval:  10 * time.Millisecond,
		RequestTimeout: 2 * time.Second,
		BackoffInitial: 20 * time.Millisecond,
		BackoffMax:     100 * time.Millisecond,
	}, grpc.WithPerRPCCredentials(platformevents.NewIngestCredentials(ctx, h.hydra.PublicBaseURL+"/oauth2/token", clientID, clientSecret)))
	if err != nil {
		t.Fatalf("platformevents.Dial: %v", err)
	}
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), notificationE2ESettleTimeout)
		defer cancel()
		_ = sender.Shutdown(shutdownCtx)
	})

	listFor := func(recipientID string) []notificationrepo.EventWithRead {
		page, err := events.List(ctx, recipientID, notificationrepo.ListOptions{PageSize: 10})
		if err != nil {
			t.Fatalf("List(%s): %v", recipientID, err)
		}
		return page.Events
	}
	settle := func() {
		flushCtx, cancelFlush := context.WithTimeout(ctx, notificationE2ESettleTimeout)
		defer cancelFlush()
		if err := sender.Flush(flushCtx); err != nil {
			t.Fatalf("flush sender: %v", err)
		}
		// PublishEvents only queued the fan-out; resolve the recipients now.
		drainFanOut()
	}
	return orchestratorFanout{sender: sender, settle: settle, listFor: listFor}
}

// TestDatabaseProvisioned_NotifiesOnlyHoldersOfOrchestratorNotificationsReceive proves the
// Orchestrator's events reach people at all: a Database becoming Ready, recorded by the real
// DatabaseReconciler, goes through the real notification-worker ingest and PROJECT-scope
// fan-out to the writer-tier holders of orchestrator.notifications.receive (declared by
// Application Service's catalog), never a reader nor an unbound principal.
func TestDatabaseProvisioned_NotifiesOnlyHoldersOfOrchestratorNotificationsReceive(t *testing.T) {
	f := startOrchestratorFanout(t)
	ctx := context.Background()

	// Orchestrator side: the real DatabaseReconciler over an in-memory Kubernetes API, with the
	// CNPG operator played by the test.
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add client-go scheme: %v", err)
	}
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("add paas scheme: %v", err)
	}
	for _, gvk := range []schema.GroupVersionKind{orchestrator.DatabaseClusterGVK, orchestrator.DatabaseScheduledBackupGVK, orchestrator.DatabaseObjectStoreGVK} {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		list := gvk
		list.Kind += "List"
		scheme.AddKnownTypeWithName(list, &unstructured.UnstructuredList{})
	}
	db := &paasv1beta1.Database{
		Name: orchestratorDatabaseName, Namespace: orchestratorDatabaseNamespace, UID: "uid-fanout", Generation: 1,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     orchestratorNotificationProjectID,
			paasv1beta1.LabelEnvironmentID: "e1",
			paasv1beta1.LabelDatabaseID:    orchestratorDatabaseName,
		},
		Spec: paasv1beta1.DatabaseSpec{
			Name: "orders-db", DisplayName: "orders-db", Engine: paasv1beta1.DatabaseEnginePostgres, Version: "17",
			Plan: paasv1beta1.DatabasePlanNano, StorageGB: 5, DeletionProtection: true,
		},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(db).WithStatusSubresource(&paasv1beta1.Database{}).Build()
	reconciler := &orchestrator.DatabaseReconciler{Client: kube, Notifications: f.sender}
	req := reconcile.Request{Namespace: orchestratorDatabaseNamespace, Name: orchestratorDatabaseName}
	if _, err := reconciler.Reconcile(ctx, req); err != nil {
		t.Fatalf("first reconcile: %v", err)
	}
	cluster := &unstructured.Unstructured{}
	cluster.SetGroupVersionKind(orchestrator.DatabaseClusterGVK)
	if err := kube.Get(ctx, req.NamespacedName, cluster); err != nil {
		t.Fatalf("get Cluster: %v", err)
	}
	if err := unstructured.SetNestedMap(cluster.Object, map[string]any{
		"phase": "Cluster in healthy state", "readyInstances": int64(1), "instances": int64(1),
	}, "status"); err != nil {
		t.Fatalf("set Cluster status: %v", err)
	}
	if err := kube.Update(ctx, cluster); err != nil {
		t.Fatalf("update Cluster: %v", err)
	}

	// Act
	if _, err := reconciler.Reconcile(ctx, req); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	f.settle()

	// Assert
	got := f.listFor(orchestratorNotificationTactician)
	if len(got) != 1 || got[0].EventType != "database.provisioned" || got[0].SourceService != orchestratorNotificationSource || got[0].ProjectID == nil || *got[0].ProjectID != orchestratorNotificationProjectID {
		t.Fatalf("Tactician (holds orchestrator.notifications.receive) got %+v, want exactly the database.provisioned event", got)
	}
	for name, id := range map[string]string{"Scout (reader tier only)": orchestratorNotificationScout, "unbound principal": orchestratorNotificationOutsider} {
		if got := f.listFor(id); len(got) != 0 {
			t.Errorf("%s got %+v, want no notifications", name, got)
		}
	}
}

// TestKVProvisioned_NotifiesOnlyHoldersOfOrchestratorNotificationsReceive is the same fan-out for
// a KVStore becoming Ready, recorded by the real KVStoreReconciler: kv.provisioned reaches the
// holders of orchestrator.notifications.receive, which Application Service's catalog declares
// (kv declares no key of its own), and nobody else.
func TestKVProvisioned_NotifiesOnlyHoldersOfOrchestratorNotificationsReceive(t *testing.T) {
	ctx := context.Background()
	f := startOrchestratorFanout(t)

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add client-go scheme: %v", err)
	}
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("add paas scheme: %v", err)
	}
	kv := &paasv1beta1.KVStore{
		Name: orchestratorKVName, Namespace: orchestratorDatabaseNamespace, UID: "uid-kv-fanout", Generation: 1,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     orchestratorNotificationProjectID,
			paasv1beta1.LabelEnvironmentID: "e1",
		},
		Spec: paasv1beta1.KVStoreSpec{Name: "sessions", DisplayName: "sessions", Plan: paasv1beta1.KVPlanNano, EvictionPolicy: paasv1beta1.KVEvictionAllKeysLRU, Persistence: paasv1beta1.KVPersistenceNone},
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(kv).WithStatusSubresource(&paasv1beta1.KVStore{}, &appsv1.Deployment{}).Build()
	reconciler := &orchestrator.KVStoreReconciler{Client: kube, Notifications: f.sender}
	req := reconcile.Request{Namespace: orchestratorDatabaseNamespace, Name: orchestratorKVName}
	if _, err := reconciler.Reconcile(ctx, req); err != nil {
		t.Fatalf("first reconcile: %v", err)
	}
	var dep appsv1.Deployment
	if err := kube.Get(ctx, req.NamespacedName, &dep); err != nil {
		t.Fatalf("get Deployment: %v", err)
	}
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if err := kube.Status().Update(ctx, &dep); err != nil {
		t.Fatalf("update Deployment status: %v", err)
	}

	// Act
	if _, err := reconciler.Reconcile(ctx, req); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	f.settle()

	// Assert
	got := f.listFor(orchestratorNotificationTactician)
	if len(got) != 1 || got[0].EventType != "kv.provisioned" || got[0].SourceService != orchestratorNotificationSource || got[0].ProjectID == nil || *got[0].ProjectID != orchestratorNotificationProjectID {
		t.Fatalf("Tactician (holds orchestrator.notifications.receive) got %+v, want exactly the kv.provisioned event", got)
	}
	for name, id := range map[string]string{"Scout (reader tier only)": orchestratorNotificationScout, "unbound principal": orchestratorNotificationOutsider} {
		if got := f.listFor(id); len(got) != 0 {
			t.Errorf("%s got %+v, want no notifications", name, got)
		}
	}
}
