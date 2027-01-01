package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/eventbus"
	"github.com/lon9/minerva/pkg/eventbus/natstest"
	"github.com/lon9/minerva/pkg/projectservices"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/project"
	"github.com/lon9/minerva/services/storage"
)

const (
	serviceEnablementE2EConsumer = "e2e-iam-admin-project-services"
	serviceEnablementE2ETimeout  = 10 * time.Second
	serviceEnablementE2EPoll     = 50 * time.Millisecond
)

// staticEndpointResolver and noopServiceNotifier stand in for the registry
// lookup and the target service's OnProjectServiceEnabled call, which this
// test does not exercise.
type staticEndpointResolver struct{}

func (staticEndpointResolver) ResolveEndpoint(context.Context, string) (string, error) {
	return "storage:9000", nil
}

type noopServiceNotifier struct{}

func (noopServiceNotifier) NotifyProjectServiceEnabled(context.Context, string, string) error {
	return nil
}

// TestServiceEnablementToAuthz_EnableAndDisableReachCheckPermissionThroughNATS
// covers ADR-0100 end to end: enabling or disabling an OPT_IN service on the
// Project Service's Postgres is relayed over a real NATS JetStream, applied by
// the IAM Admin subscriber (project_service_enablements + L2 invalidation, real
// Postgres and Valkey), and changes what the real IAM Authz service grants -
// with a denial that says "service not enabled" only to a principal that holds
// the permission.
func TestServiceEnablementToAuthz_EnableAndDisableReachCheckPermissionThroughNATS(t *testing.T) {
	ctx := t.Context()

	// Arrange: IAM side (real Postgres + Valkey).
	iamPool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(iamPool)
	roleRepo := repo.NewRoleRepository(iamPool)
	roleBindingRepo := repo.NewRoleBindingRepository(iamPool)
	groupRepo := repo.NewGroupRepository(iamPool)
	enabledRepo := repo.NewProjectServiceEnablementRepository(iamPool)
	trustedRepo := repo.NewTrustedSystemServiceRepository(iamPool)
	permCache := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "project", project.PermissionSpecs, project.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register project catalog: %v", err)
	}
	if err := catalog.RegisterCatalog(ctx, "storage", storage.PermissionSpecs, storage.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register storage catalog: %v", err)
	}
	strategos, err := catalog.GetRoleByName(ctx, "strategos")
	if err != nil {
		t.Fatalf("get strategos role: %v", err)
	}

	// Storage declares itself OPT_IN (ADR-0076); project is not registered as
	// OPT_IN, so its permissions are never masked.
	var saID, userID string
	if err := iamPool.QueryRow(ctx, `INSERT INTO service_accounts (project_id, name) VALUES (gen_random_uuid(), 'storage-sa') RETURNING id`).Scan(&saID); err != nil {
		t.Fatalf("insert service account: %v", err)
	}
	if err := iamPool.QueryRow(ctx, `INSERT INTO users (email) VALUES ('op@example.com') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := trustedRepo.Register(ctx, saID, userID, "storage", "storage:9000", ""); err != nil {
		t.Fatalf("register trusted service: %v", err)
	}
	if err := trustedRepo.SetLifecycle(ctx, "storage", repo.ServiceLifecycle{Enablement: "OPT_IN"}); err != nil {
		t.Fatalf("set storage lifecycle: %v", err)
	}

	// Arrange: Project side (real Postgres).
	projectPool := projectdbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(projectPool)
	enablements := projectrepo.NewServiceEnablementRepository(projectPool)
	created, err := projects.Create(ctx, "e2e-app", "creator", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	const enabler = "00000000-0000-4000-8000-0000000000e1"
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-4000-8000-0000000000a1"}
	mallory := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-4000-8000-0000000000b1"}
	if _, err := roleBindingRepo.Create(ctx, rbac.RoleBinding{ProjectID: created.ID, Principal: alice, RoleID: strategos.ID}); err != nil {
		t.Fatalf("bind alice: %v", err)
	}

	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo,
		iamauthz.WithEffectivePermissionsCache(permCache),
		iamauthz.WithServiceEnablements(enabledRepo, trustedRepo),
	)

	// Arrange: the bus, the publisher side (relay) and the subscriber side.
	bus, err := eventbus.Connect(natstest.NewServer(t))
	if err != nil {
		t.Fatalf("connect bus: %v", err)
	}
	t.Cleanup(bus.Close)
	if err := bus.EnsureStream(ctx, projectservices.StreamSpec()); err != nil {
		t.Fatalf("ensure stream: %v", err)
	}
	servicesService := admin.NewProjectServicesService(enabledRepo, permCache)
	stopSubscription, err := projectservices.Subscribe(ctx, bus, serviceEnablementE2EConsumer, servicesService.Apply)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	t.Cleanup(stopSubscription)
	relay := project.NewServicesRelay(enablements, project.ServicesPublisherFunc(func(ctx context.Context, ev projectservices.Event) error {
		return projectservices.Publish(ctx, bus, ev)
	}))
	enablement := project.NewServiceEnablementService(enablements, staticEndpointResolver{}, noopServiceNotifier{})

	decide := func(principal rbac.Principal, key string) iamauthz.Decision {
		t.Helper()
		d, err := authzSvc.CheckPermissionDecision(ctx, created.ID, principal, key)
		if err != nil {
			t.Fatalf("CheckPermissionDecision(%s): %v", key, err)
		}
		return d
	}
	// awaitDecision polls until alice's decision on the storage permission
	// matches, since the subscriber applies events asynchronously.
	awaitDecision := func(step string, want iamauthz.Decision) {
		t.Helper()
		deadline := time.Now().Add(serviceEnablementE2ETimeout)
		for {
			got := decide(alice, storage.PermissionBucketsCreate)
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: decision = %+v, want %+v", step, got, want)
			}
			time.Sleep(serviceEnablementE2EPoll)
		}
	}

	// Act / Assert: nothing is enabled yet. alice holds the permission through
	// strategos, so she is told the service is not enabled (this also primes L2).
	if d := decide(alice, storage.PermissionBucketsCreate); d.Allowed || d.Reason != iamauthz.DenyReasonServiceNotEnabled {
		t.Fatalf("before enabling: %+v, want denied with DenyReasonServiceNotEnabled", d)
	}
	if d := decide(alice, project.PermissionProjectRead); !d.Allowed {
		t.Fatalf("a permission of a service that is not OPT_IN was masked: %+v", d)
	}
	// mallory holds nothing, so she must not learn that storage is disabled.
	if d := decide(mallory, storage.PermissionBucketsCreate); d.Allowed || d.Reason != iamauthz.DenyReasonPermissionDenied {
		t.Fatalf("mallory before enabling: %+v, want denied with DenyReasonPermissionDenied", d)
	}

	if _, err := enablement.EnableService(ctx, created.ID, "storage", enabler); err != nil {
		t.Fatalf("EnableService: %v", err)
	}
	if err := relay.Relay(ctx); err != nil {
		t.Fatalf("relay after enabling: %v", err)
	}
	awaitDecision("after EnableService", iamauthz.Decision{Allowed: true})

	if err := enablement.DisableService(ctx, created.ID, "storage"); err != nil {
		t.Fatalf("DisableService: %v", err)
	}
	if err := relay.Relay(ctx); err != nil {
		t.Fatalf("relay after disabling: %v", err)
	}
	awaitDecision("after DisableService", iamauthz.Decision{Reason: iamauthz.DenyReasonServiceNotEnabled, ServiceID: "storage"})
}
