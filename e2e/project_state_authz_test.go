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
	"github.com/lon9/minerva/pkg/projectstate"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/project"
)

const (
	projectStateE2EConsumer = "e2e-iam-admin-project-state"
	projectStateE2ETimeout  = 10 * time.Second
	projectStateE2EPoll     = 50 * time.Millisecond
)

// TestProjectStateToAuthz_LifecycleTransitionsReachCheckPermissionThroughNATS
// covers docs/todo/project-service-implementation-todo.md 8c's remaining e2e item
// (ADR-0090): a Project's lifecycle transition, written to the Project
// Service's Postgres, is relayed over a real NATS JetStream, applied by the
// IAM Admin subscriber (project_states + L2 cache invalidation, real Postgres
// and Valkey), and changes what the real IAM Authz service grants.
func TestProjectStateToAuthz_LifecycleTransitionsReachCheckPermissionThroughNATS(t *testing.T) {
	ctx := t.Context()

	// Arrange: IAM side (real Postgres + Valkey), Project side (real Postgres).
	iamPool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(iamPool)
	roleRepo := repo.NewRoleRepository(iamPool)
	roleBindingRepo := repo.NewRoleBindingRepository(iamPool)
	groupRepo := repo.NewGroupRepository(iamPool)
	stateRepo := repo.NewProjectStateRepository(iamPool)
	permCache := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "project", project.PermissionSpecs, project.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register project catalog: %v", err)
	}
	strategos, err := catalog.GetRoleByName(ctx, "strategos")
	if err != nil {
		t.Fatalf("get strategos role: %v", err)
	}

	projects := projectrepo.NewProjectRepository(projectdbtest.NewPostgres(t))
	created, err := projects.Create(ctx, "e2e-app", "creator", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	alice := rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-4000-8000-0000000000a1"}
	if _, err := roleBindingRepo.Create(ctx, rbac.RoleBinding{ProjectID: created.ID, Principal: alice, RoleID: strategos.ID}); err != nil {
		t.Fatalf("bind alice: %v", err)
	}

	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo,
		iamauthz.WithEffectivePermissionsCache(permCache),
		iamauthz.WithProjectStates(stateRepo),
	)

	// Arrange: the bus, the publisher side (relay) and the subscriber side.
	natsURL := natstest.NewServer(t)
	bus, err := eventbus.Connect(natsURL)
	if err != nil {
		t.Fatalf("connect bus: %v", err)
	}
	t.Cleanup(bus.Close)
	if err := bus.EnsureStream(ctx, projectstate.StreamSpec()); err != nil {
		t.Fatalf("ensure stream: %v", err)
	}
	stateService := admin.NewProjectStateService(stateRepo, permCache)
	stopSubscription, err := projectstate.Subscribe(ctx, bus, projectStateE2EConsumer, stateService.Apply)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	t.Cleanup(stopSubscription)
	relay := project.NewStateRelay(projects, project.StatePublisherFunc(func(ctx context.Context, ev projectstate.Event) error {
		return projectstate.Publish(ctx, bus, ev)
	}))

	check := func(key string) bool {
		t.Helper()
		ok, err := authzSvc.CheckPermission(ctx, created.ID, alice, key)
		if err != nil {
			t.Fatalf("CheckPermission(%s): %v", key, err)
		}
		return ok
	}
	transition := func(step string, apply func() error) {
		t.Helper()
		if err := apply(); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if err := relay.Relay(ctx); err != nil {
			t.Fatalf("%s: relay: %v", step, err)
		}
	}
	// awaitGrants polls until the read/write/delete grants match, since the
	// subscriber applies events asynchronously.
	awaitGrants := func(step string, read, write, del bool) {
		t.Helper()
		deadline := time.Now().Add(projectStateE2ETimeout)
		for {
			r, w, d := check(project.PermissionProjectRead), check(project.PermissionEnvironmentCreate), check(project.PermissionProjectDelete)
			if r == read && w == write && d == del {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: grants read/write/delete = %v/%v/%v, want %v/%v/%v", step, r, w, d, read, write, del)
			}
			time.Sleep(projectStateE2EPoll)
		}
	}

	// Act / Assert: ACTIVE grants everything (and primes the L2 cache).
	awaitGrants("ACTIVE", true, true, true)

	transition("RequestDeletion", func() error { return projects.RequestDeletion(ctx, created.ID, time.Now()) })
	awaitGrants("DELETE_REQUESTED keeps reads and delete (undelete) only", true, false, true)

	transition("Undelete", func() error { return projects.Undelete(ctx, created.ID) })
	awaitGrants("Undelete restores ACTIVE", true, true, true)

	transition("RequestDeletion again", func() error { return projects.RequestDeletion(ctx, created.ID, time.Now()) })
	transition("MarkDeleting", func() error { return projects.MarkDeleting(ctx, created.ID) })
	awaitGrants("DELETING keeps grants until IAM removes them (ADR-0074 order)", true, true, true)

	transition("MarkDeleted", func() error { return projects.MarkDeleted(ctx, created.ID) })
	awaitGrants("DELETED denies everything", false, false, false)
}
