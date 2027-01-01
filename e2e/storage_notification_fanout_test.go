package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/oklog/ulid/v2"
	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	notificationdbtest "github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/notification"
	"github.com/lon9/minerva/services/storage"
)

const (
	storageNotificationSourceService = "storage"
	storageNotificationProjectID     = "00000000-0000-4000-8000-0000000000d1"
	storageNotificationTactician     = "00000000-0000-4000-8000-0000000000d2"
	storageNotificationScout         = "00000000-0000-4000-8000-0000000000d3"
	storageNotificationOutsider      = "00000000-0000-4000-8000-0000000000d4"
)

// roleBindingsFromRepo lists a project's real RoleBindings from Postgres in
// the shape RecipientResolver expects from IAM Admin's ListRoleBindings.
type roleBindingsFromRepo struct{ bindings *repo.RoleBindingRepository }

func (r roleBindingsFromRepo) ListRoleBindings(ctx context.Context, in *iamv1.ListRoleBindingsRequest, _ ...grpc.CallOption) (*iamv1.ListRoleBindingsResponse, error) {
	bindings, err := r.bindings.ListByProject(ctx, in.GetProjectId())
	if err != nil {
		return nil, err
	}
	out := make([]*iamv1.RoleBinding, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, &iamv1.RoleBinding{Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: b.Principal.ID}})
	}
	return &iamv1.ListRoleBindingsResponse{RoleBindings: out}, nil
}

// noGroupMembers: the test's principals are all direct USER bindings.
type noGroupMembers struct{}

func (noGroupMembers) ListGroupMembers(context.Context, *iamv1.ListGroupMembersRequest, ...grpc.CallOption) (*iamv1.ListGroupMembersResponse, error) {
	return &iamv1.ListGroupMembersResponse{}, nil
}

// inProcessPrincipalsChecker is the real IAM Authz gRPC server's bulk check.
type inProcessPrincipalsChecker struct{ server *iamauthz.GRPCServer }

func (c inProcessPrincipalsChecker) CheckPermissionForPrincipals(ctx context.Context, in *iamv1.CheckPermissionForPrincipalsRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
	return c.server.CheckPermissionForPrincipals(ctx, in)
}

// TestStorageBucketDeletion_NotifiesOnlyHoldersOfNotificationsReceive covers
// docs/todo/storage-service-implementation-todo.md Phase 1's remaining item: a
// Bucket soft-delete published by Storage Service reaches, through the real
// notification-worker ingest and PROJECT-scope fan-out, only the principals
// holding storage.notifications.receive (writer tier: Tactician and up),
// never a Scout (reader only) nor someone with no binding on the project.
func TestStorageBucketDeletion_NotifiesOnlyHoldersOfNotificationsReceive(t *testing.T) {
	ctx := context.Background()
	h := startPlatformStatusHarness(t)

	// IAM side: real Postgres + Authz, with Storage's real catalog registered.
	iamPool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(iamPool)
	roleRepo := repo.NewRoleRepository(iamPool)
	bindingRepo := repo.NewRoleBindingRepository(iamPool)
	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, storageNotificationSourceService, storage.PermissionSpecs, storage.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register storage catalog: %v", err)
	}
	bind := func(userID, roleName string) {
		role, err := catalog.GetRoleByName(ctx, roleName)
		if err != nil {
			t.Fatalf("get role %s: %v", roleName, err)
		}
		if _, err := bindingRepo.Create(ctx, rbac.RoleBinding{
			ProjectID: storageNotificationProjectID,
			Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: userID},
			RoleID:    role.ID,
		}); err != nil {
			t.Fatalf("bind %s as %s: %v", userID, roleName, err)
		}
	}
	bind(storageNotificationTactician, "tactician")
	bind(storageNotificationScout, "scout")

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
	trustedID, clientID, clientSecret := h.createServiceAccount(t, "notification-e2e-storage-service")
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: trustedID, ServiceName: storageNotificationSourceService,
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	sender, err := platformevents.Dial(ingestAddr, platformevents.Config{
		SourceService:  storageNotificationSourceService,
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

	// Storage side: the real Service/Server over an in-memory Kubernetes API.
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add client-go scheme: %v", err)
	}
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		t.Fatalf("add paas scheme: %v", err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&paasv1beta1.Bucket{}).Build()
	service := storage.NewService(kube)
	server := storage.NewServer(service, authztest.NewAllowAllPermissionChecker(), storage.WithNotificationRecorder(sender))
	bucketName := "assets-" + strings.ToLower(ulid.Make().String()[20:])
	if _, err := service.CreateBucket(ctx, storageNotificationProjectID, bucketName, "env-1", nil, ""); err != nil {
		t.Fatalf("CreateBucket: %v", err)
	}

	// Act
	delReq := &storagev1.DeleteBucketRequest{ProjectId: storageNotificationProjectID, BucketName: bucketName}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, storageNotificationTactician)
	if _, err := server.DeleteBucket(connecttest.WithRequest(t, ctx, delReq)); err != nil {
		t.Fatalf("DeleteBucket: %v", err)
	}
	flushCtx, cancelFlush := context.WithTimeout(ctx, notificationE2ESettleTimeout)
	defer cancelFlush()
	if err := sender.Flush(flushCtx); err != nil {
		t.Fatalf("flush sender: %v", err)
	}
	// PublishEvents only queued the fan-out; resolve the recipients now.
	drainFanOut()

	// Assert
	listFor := func(recipientID string) []notificationrepo.EventWithRead {
		page, err := events.List(ctx, recipientID, notificationrepo.ListOptions{PageSize: 10})
		if err != nil {
			t.Fatalf("List(%s): %v", recipientID, err)
		}
		return page.Events
	}
	got := listFor(storageNotificationTactician)
	if len(got) != 1 || got[0].EventType != "bucket.delete_requested" || got[0].SourceService != storageNotificationSourceService || got[0].ProjectID == nil || *got[0].ProjectID != storageNotificationProjectID {
		t.Fatalf("Tactician (holds storage.notifications.receive) got %+v, want exactly the bucket.delete_requested event", got)
	}
	for name, id := range map[string]string{"Scout (reader tier only)": storageNotificationScout, "unbound principal": storageNotificationOutsider} {
		if got := listFor(id); len(got) != 0 {
			t.Errorf("%s got %+v, want no notifications", name, got)
		}
	}
}
