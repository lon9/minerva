package e2e

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/nodeagent"
	"github.com/lon9/minerva/services/project"
)

const (
	deletionCacheL1TTL     = 5 * time.Second
	deletionCacheL1Cap     = 100
	deletionCacheProjectID = "00000000-0000-4000-8000-0000000000c1"
	deletionCacheUserID    = "00000000-0000-4000-8000-0000000000a2"
)

// inProcessAuthz adapts the real IAM Authz gRPC server to the Node Agent's
// backend client, so the e2e drives the same L1 -> L2/L3 path without a socket.
type inProcessAuthz struct{ server *iamauthz.GRPCServer }

func (b inProcessAuthz) CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return b.server.CheckPermission(ctx, in)
}

func (b inProcessAuthz) CheckPermissions(ctx context.Context, in *iamv1.CheckPermissionsRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionsResponse, error) {
	return b.server.CheckPermissions(ctx, in)
}

func (b inProcessAuthz) CheckPermissionForPrincipals(ctx context.Context, in *iamv1.CheckPermissionForPrincipalsRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
	return b.server.CheckPermissionForPrincipals(ctx, in)
}

func (b inProcessAuthz) ListEffectivePermissions(ctx context.Context, in *iamv1.ListEffectivePermissionsRequest, _ ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	return b.server.ListEffectivePermissions(ctx, in)
}

// noServiceAccounts stands in for the ServiceAccount service: this test's
// project has none, and Hydra is not the subject here.
type noServiceAccounts struct{}

func (noServiceAccounts) List(context.Context, string, int, string) ([]repo.ServiceAccount, string, error) {
	return nil, "", nil
}

func (noServiceAccounts) Delete(context.Context, string) error { return nil }

// TestProjectDeletion_CachedAllowDecisionsDoNotSurviveIAMProjectDeletion
// covers docs/todo/iam-implementation-todo.md Phase 15's last item (ADR-0074
// addendum (a)): once IAM has run its part of the Project deletion cascade, a
// previously cached allow must not answer CheckPermission any more - neither
// from the shared L2 (Valkey, invalidated explicitly) nor from a Node Agent's
// L1 (not invalidated; it ages out within its TTL).
func TestProjectDeletion_CachedAllowDecisionsDoNotSurviveIAMProjectDeletion(t *testing.T) {
	ctx := t.Context()

	// Arrange: real Postgres + Valkey behind the real Authz service.
	pool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	roleBindingRepo := repo.NewRoleBindingRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	permCache := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "project", project.PermissionSpecs, project.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register project catalog: %v", err)
	}
	strategos, err := catalog.GetRoleByName(ctx, "strategos")
	if err != nil {
		t.Fatalf("get strategos role: %v", err)
	}
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: deletionCacheUserID}
	if _, err := roleBindingRepo.Create(ctx, rbac.RoleBinding{ProjectID: deletionCacheProjectID, Principal: user, RoleID: strategos.ID}); err != nil {
		t.Fatalf("bind user: %v", err)
	}

	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo,
		iamauthz.WithEffectivePermissionsCache(permCache),
	)

	now := time.Now()
	l1 := nodeagent.NewCache(deletionCacheL1Cap, deletionCacheL1TTL, nodeagent.WithClock(func() time.Time { return now }))
	nodeAgent := nodeagent.NewServer(inProcessAuthz{server: iamauthz.NewGRPCServer(authzSvc)}, l1)
	req := &iamv1.CheckPermissionRequest{
		ProjectId:     deletionCacheProjectID,
		Principal:     &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: deletionCacheUserID},
		PermissionKey: project.PermissionProjectRead,
	}

	// Prime both tiers: the Node Agent's L1 and, through the miss, the shared L2.
	primed, err := nodeAgent.CheckPermission(ctx, req)
	if err != nil || !primed.GetAllowed() {
		t.Fatalf("before deletion: allowed=%v err=%v, want allowed", primed.GetAllowed(), err)
	}

	// Act: IAM's part of the deletion cascade.
	deletion := admin.NewProjectDeletionService(noServiceAccounts{}, repo.NewProjectDataRepository(pool), permCache)
	if err := deletion.DeleteProjectData(ctx, deletionCacheProjectID); err != nil {
		t.Fatalf("DeleteProjectData: %v", err)
	}

	// Assert L2: the shared cache no longer answers allow.
	l2Allowed, err := authzSvc.CheckPermission(ctx, deletionCacheProjectID, user, project.PermissionProjectRead)
	if err != nil {
		t.Fatalf("CheckPermission after deletion: %v", err)
	}
	if l2Allowed {
		t.Error("L2/L3: CheckPermission still allows after the project's data was deleted")
	}

	// Assert L1: the Node Agent's entry ages out within its TTL, then denies.
	now = now.Add(deletionCacheL1TTL + time.Second)
	l1Resp, err := nodeAgent.CheckPermission(ctx, req)
	if err != nil {
		t.Fatalf("Node Agent CheckPermission after TTL: %v", err)
	}
	if l1Resp.GetAllowed() {
		t.Error("L1: Node Agent still allows after its cache TTL elapsed")
	}
}
