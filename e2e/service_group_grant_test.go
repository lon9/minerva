package e2e

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/registry"
	"github.com/lon9/minerva/services/storage"
)

// noopClientAudiences stands in for Hydra: the ServiceAccounts here have no
// Hydra client, so the registry never asks it to change an audience.
type noopClientAudiences struct{}

func (noopClientAudiences) AddClientAudience(context.Context, string, string) error    { return nil }
func (noopClientAudiences) RemoveClientAudience(context.Context, string, string) error { return nil }

// TestServiceGroupGrant_OneBindingAuthorizesEveryServiceAccountOfTheService
// covers ADR-0098 end to end on real Postgres and Valkey: a service grants a role
// it declared to its service group once, and CheckPermission then allows every
// ServiceAccount that joins that group - including one registered after the grant -
// without any RoleBinding being added on the tenant Project.
func TestServiceGroupGrant_OneBindingAuthorizesEveryServiceAccountOfTheService(t *testing.T) {
	ctx := context.Background()

	// Arrange: IAM (real Postgres + Valkey) with Storage's catalog registered.
	pool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	roleBindingRepo := repo.NewRoleBindingRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	trustedRepo := repo.NewTrustedSystemServiceRepository(pool)
	permCache := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "storage", storage.PermissionSpecs, storage.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register storage catalog: %v", err)
	}

	insertServiceAccount := func(name string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO service_accounts (project_id, name) VALUES (gen_random_uuid(), $1) RETURNING id`, name).Scan(&id); err != nil {
			t.Fatalf("insert service account %s: %v", name, err)
		}
		return id
	}
	var operatorID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ('op-group@example.com') RETURNING id`).Scan(&operatorID); err != nil {
		t.Fatalf("insert operator: %v", err)
	}
	controlPlaneSA := insertServiceAccount("audit")
	clusterBSA := insertServiceAccount("audit-cluster-b")

	groupService := admin.NewServiceGroupService(groupRepo, admin.NewGroupMembershipService(groupRepo, permCache), "00000000-0000-0000-0000-000000000000")
	trusted := admin.NewTrustedSystemServiceService(trustedRepo, accountLookup{ids: map[string]bool{controlPlaneSA: true, clusterBSA: true}}, noopClientAudiences{}, admin.WithServiceGroupMembership(groupService))
	platform := admin.NewPlatformServer(catalog, permRepo, nil, nil, "00000000-0000-0000-0000-000000000000",
		nil, nil, trusted, admin.NewRoleBindingService(roleBindingRepo, permCache), groupService)
	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo, iamauthz.WithEffectivePermissionsCache(permCache))

	// The audit service declares the one role it may grant (what DescribeCatalog
	// carries, pulled by InitializeServiceCatalog).
	if err := trusted.Register(ctx, controlPlaneSA, operatorID, "audit", "audit:9000", "audit"); err != nil {
		t.Fatalf("register audit: %v", err)
	}
	if err := trusted.SetLifecycle(ctx, "audit", repo.ServiceLifecycle{Enablement: "ALWAYS_ON", GrantableRoles: []string{storage.BucketReaderRoleName}}); err != nil {
		t.Fatalf("declare grantable roles: %v", err)
	}

	const tenantProject = "00000000-0000-4000-8000-0000000000c1"
	controlPlane := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: controlPlaneSA}
	clusterB := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: clusterBSA}
	decide := func(p rbac.Principal) iamauthz.Decision {
		t.Helper()
		d, err := authzSvc.CheckPermissionDecision(ctx, tenantProject, p, storage.PermissionBucketsRead)
		if err != nil {
			t.Fatalf("CheckPermissionDecision: %v", err)
		}
		return d
	}
	grantAs := func(saID, role string) error {
		req := &iamv1.GrantRoleToServiceGroupRequest{ProjectId: tenantProject, RoleName: role}
		ctx, info := connect.NewClientContext(ctx)
		info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
		info.RequestHeader().Set(forwardauth.HeaderPrincipalID, saID)
		info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		_, err := platform.GrantRoleToServiceGroup(connecttest.WithRequest(t, ctx, req))
		return err
	}

	// Act / Assert: nothing is granted yet; evaluating primes the L2 cache with a denial.
	if d := decide(controlPlane); d.Allowed {
		t.Fatalf("before the grant: %+v, want denied", d)
	}

	// Act: the control-plane ServiceAccount grants the declared role to its group, once.
	if err := grantAs(controlPlaneSA, storage.BucketReaderRoleName); err != nil {
		t.Fatalf("GrantRoleToServiceGroup: %v", err)
	}

	// Assert: it is allowed, through the group; the cached denial was invalidated.
	if d := decide(controlPlane); !d.Allowed {
		t.Fatalf("after the grant: %+v, want allowed", d)
	}

	// Act / Assert: a ServiceAccount that is not yet in the group is not authorized.
	if d := decide(clusterB); d.Allowed {
		t.Fatalf("cluster-b before joining: %+v, want denied (this also primes L2)", d)
	}

	// Act: cluster-b is registered into the service's group - no RoleBinding is added.
	if err := trusted.Register(ctx, clusterBSA, operatorID, "", "", "audit"); err != nil {
		t.Fatalf("register cluster-b: %v", err)
	}

	// Assert: it is authorized at once, with no backfill and despite the cached denial.
	if d := decide(clusterB); !d.Allowed {
		t.Fatalf("cluster-b after joining: %+v, want allowed", d)
	}

	// Act: the same grant again is AlreadyExists (callers treat that as success).
	if err := grantAs(clusterBSA, storage.BucketReaderRoleName); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("repeated grant: %v, want AlreadyExists", err)
	}

	// Assert: a role the service did not declare is refused, even a real predefined one.
	if err := grantAs(controlPlaneSA, storage.DataWriterRoleName); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("undeclared role: %v, want PermissionDenied", err)
	}

	// Act: cluster-b leaves (revoked).
	if err := trusted.Revoke(ctx, clusterBSA); err != nil {
		t.Fatalf("revoke cluster-b: %v", err)
	}

	// Assert: it is no longer authorized, the control-plane account still is.
	if d := decide(clusterB); d.Allowed {
		t.Fatalf("cluster-b after revoke: %+v, want denied", d)
	}
	if d := decide(controlPlane); !d.Allowed {
		t.Fatalf("control plane after cluster-b's revoke: %+v, want allowed", d)
	}
}

// accountLookup answers Get for the ServiceAccounts a test inserted; the registry
// only needs to know they exist.
type accountLookup struct{ ids map[string]bool }

func (a accountLookup) Get(_ context.Context, id string) (repo.ServiceAccount, error) {
	if !a.ids[id] {
		return repo.ServiceAccount{}, repo.ErrNotFound
	}
	return repo.ServiceAccount{ID: id}, nil
}

// TestServiceGroupGrant_CacheSyncAccountPullsOnlyProjectsThatEnabledRegistry covers
// ADR-0151 on real Postgres and Valkey: a per-cluster pull-through cache sync
// account is an ordinary ServiceAccount (not a trusted system service) that joins
// registry-controllers. Registry's self-grant of the puller role on a Project then
// lets it read that Project's repositories, and nothing else: no other Project,
// and no write.
func TestServiceGroupGrant_CacheSyncAccountPullsOnlyProjectsThatEnabledRegistry(t *testing.T) {
	ctx := context.Background()

	// Arrange: IAM with Registry's catalog and its declared grantable role.
	pool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	roleBindingRepo := repo.NewRoleBindingRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	trustedRepo := repo.NewTrustedSystemServiceRepository(pool)
	permCache := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "registry", registry.PermissionSpecs, registry.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register registry catalog: %v", err)
	}

	insertServiceAccount := func(name string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO service_accounts (project_id, name) VALUES (gen_random_uuid(), $1) RETURNING id`, name).Scan(&id); err != nil {
			t.Fatalf("insert service account %s: %v", name, err)
		}
		return id
	}
	var operatorID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ('op-cache@example.com') RETURNING id`).Scan(&operatorID); err != nil {
		t.Fatalf("insert operator: %v", err)
	}
	registrySA := insertServiceAccount("registry")
	cacheSyncSA := insertServiceAccount("cache-sync-cluster-b")

	groupService := admin.NewServiceGroupService(groupRepo, admin.NewGroupMembershipService(groupRepo, permCache), "00000000-0000-0000-0000-000000000000")
	trusted := admin.NewTrustedSystemServiceService(trustedRepo, accountLookup{ids: map[string]bool{registrySA: true}}, noopClientAudiences{}, admin.WithServiceGroupMembership(groupService))
	platform := admin.NewPlatformServer(catalog, permRepo, nil, nil, "00000000-0000-0000-0000-000000000000",
		nil, nil, trusted, admin.NewRoleBindingService(roleBindingRepo, permCache), groupService)
	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo, iamauthz.WithEffectivePermissionsCache(permCache))

	if err := trusted.Register(ctx, registrySA, operatorID, "registry", "registry:9000", "registry"); err != nil {
		t.Fatalf("register registry: %v", err)
	}
	if err := trusted.SetLifecycle(ctx, "registry", repo.ServiceLifecycle{Enablement: "OPT_IN", GrantableRoles: []string{registry.PullerRoleName}}); err != nil {
		t.Fatalf("declare grantable roles: %v", err)
	}

	const (
		enabledProject  = "00000000-0000-4000-8000-0000000000d1"
		disabledProject = "00000000-0000-4000-8000-0000000000d2"
	)
	cacheSync := rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: cacheSyncSA}
	decide := func(project, permission string) iamauthz.Decision {
		t.Helper()
		d, err := authzSvc.CheckPermissionDecision(ctx, project, cacheSync, permission)
		if err != nil {
			t.Fatalf("CheckPermissionDecision: %v", err)
		}
		return d
	}

	// Act: Registry's OnProjectServiceEnabled self-grants the puller role to its group.
	req := &iamv1.GrantRoleToServiceGroupRequest{ProjectId: enabledProject, RoleName: registry.PullerRoleName}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, registrySA)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	if _, err := platform.GrantRoleToServiceGroup(connecttest.WithRequest(t, ctx, req)); err != nil {
		t.Fatalf("GrantRoleToServiceGroup: %v", err)
	}

	// Assert: before joining the group, the cache sync account reads nothing (primes L2).
	if d := decide(enabledProject, registry.PermissionRepositoriesRead); d.Allowed {
		t.Fatalf("before joining: %+v, want denied", d)
	}

	// Act: the cluster join adds the plain ServiceAccount to registry-controllers.
	if err := groupService.Join(ctx, "registry", cacheSyncSA); err != nil {
		t.Fatalf("join registry-controllers: %v", err)
	}

	// Assert: it can pull the enabled Project at once, despite the cached denial...
	if d := decide(enabledProject, registry.PermissionRepositoriesRead); !d.Allowed {
		t.Fatalf("enabled project read: %+v, want allowed", d)
	}
	// ...but not a Project that did not enable Registry, and it cannot write.
	if d := decide(disabledProject, registry.PermissionRepositoriesRead); d.Allowed {
		t.Fatalf("disabled project read: %+v, want denied", d)
	}
	if d := decide(enabledProject, registry.PermissionRepositoriesWrite); d.Allowed {
		t.Fatalf("enabled project write: %+v, want denied", d)
	}

	// Act: the cluster is removed (group membership revoked).
	if err := groupService.Leave(ctx, "registry", cacheSyncSA); err != nil {
		t.Fatalf("leave registry-controllers: %v", err)
	}

	// Assert: the cluster-wide revocation takes effect immediately.
	if d := decide(enabledProject, registry.PermissionRepositoriesRead); d.Allowed {
		t.Fatalf("after removal: %+v, want denied", d)
	}
}
