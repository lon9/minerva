package e2e

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	notificationdbtest "github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/svcgraph"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/audit"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/notification"
	"github.com/lon9/minerva/services/project"
)

const (
	cascadeUserID = "00000000-0000-4000-8000-0000000000d1"
	// cascadeStepBeyondBackoff moves the clock past the longest retry backoff
	// (one hour), so every failed task is due again on the next Tick.
	cascadeStepBeyondBackoff = 2 * time.Hour
	iamServiceName           = "iam"
	notificationServiceName  = "notification"
	auditServiceName         = "audit"
	// cascadeOtherProjectID owns the notification the cascade must not touch.
	cascadeOtherProjectID = "00000000-0000-4000-8000-0000000000e2"
)

// cascadeRegistry is the fixed dependency graph of ADR-0075 Decision 5:
// Release -> Build -> Application/Registry/Storage -> IAM, plus Notification ->
// IAM, and Audit -> IAM (hard) / Storage (soft: the archive needs a Bucket only
// when configured). Every service hard-depends on IAM, so IAM is the last stage
// of a deletion; nothing depends on Notification or Audit, so both run in the
// first stage - Audit therefore stops archiving before Storage deletes the
// Bucket.
type cascadeRegistry struct{}

func (cascadeRegistry) ListRegisteredServices(context.Context) ([]project.RegisteredService, error) {
	svc := func(name string, deps ...string) project.RegisteredService {
		edges := make([]svcgraph.Edge, len(deps))
		for i, d := range deps {
			edges[i] = svcgraph.Edge{To: d, Kind: svcgraph.Hard}
		}
		return project.RegisteredService{Name: name, Endpoint: name, HandlesProjectDeletion: true, DependsOn: edges}
	}
	return []project.RegisteredService{
		svc("release", "build", iamServiceName),
		svc("build", "application", "registry", "storage", iamServiceName),
		svc("application", iamServiceName),
		svc("registry", iamServiceName),
		svc("storage", iamServiceName),
		svc(notificationServiceName, iamServiceName),
		{Name: auditServiceName, Endpoint: auditServiceName, HandlesProjectDeletion: true, DependsOn: []svcgraph.Edge{
			{To: iamServiceName, Kind: svcgraph.Hard},
			{To: "storage", Kind: svcgraph.Soft},
		}},
		svc(iamServiceName),
	}, nil
}

// cascadeDeleter answers OnProjectDeleted: IAM's call runs the real
// ProjectDeletionService (real Postgres + Valkey); the other services are
// recorded and answered DONE, or FAILED while failing[name] is set.
type cascadeDeleter struct {
	iam          *admin.ProjectDeletionService
	notification *notification.ServiceOperatorServer
	audit        *audit.ServiceOperatorServer

	mu      sync.Mutex
	calls   []string
	failing map[string]bool
}

func (d *cascadeDeleter) OnProjectDeleted(ctx context.Context, endpoint, projectID, _ string) (project.DeletionResult, error) {
	d.mu.Lock()
	d.calls = append(d.calls, endpoint)
	failing := d.failing[endpoint]
	d.mu.Unlock()

	if failing {
		return project.DeletionResult{Status: project.DeletionFailed, Reason: endpoint + " is down"}, nil
	}
	switch endpoint {
	case iamServiceName:
		if err := d.iam.DeleteProjectData(ctx, projectID); err != nil {
			return project.DeletionResult{}, err
		}
	case notificationServiceName:
		return d.notificationOnProjectDeleted(ctx, projectID)
	case auditServiceName:
		return d.auditOnProjectDeleted(ctx, projectID)
	}
	return project.DeletionResult{Status: project.DeletionDone}, nil
}

// auditOnProjectDeleted calls Audit Log Service's real OnProjectDeleted
// handler (real Postgres) as Project Service's own trusted ServiceAccount.
func (d *cascadeDeleter) auditOnProjectDeleted(ctx context.Context, projectID string) (project.DeletionResult, error) {
	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	resp, err := d.audit.OnProjectDeleted(connecttest.ServerContext(ctx), req)
	if err != nil {
		return project.DeletionResult{}, err
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		return project.DeletionResult{Status: project.DeletionFailed, Reason: resp.GetReason()}, nil
	}
	return project.DeletionResult{Status: project.DeletionDone}, nil
}

// notificationOnProjectDeleted calls Notification Service's real
// OnProjectDeleted handler (real Postgres) as Project Service's own trusted
// ServiceAccount, which is the only caller its guard admits.
func (d *cascadeDeleter) notificationOnProjectDeleted(ctx context.Context, projectID string) (project.DeletionResult, error) {
	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	resp, err := d.notification.OnProjectDeleted(connecttest.ServerContext(ctx), req)
	if err != nil {
		return project.DeletionResult{}, err
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		return project.DeletionResult{Status: project.DeletionFailed, Reason: resp.GetReason()}, nil
	}
	return project.DeletionResult{Status: project.DeletionDone}, nil
}

func (d *cascadeDeleter) setFailing(name string, failing bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failing[name] = failing
}

// takeCalls returns and clears the services called since the last take.
func (d *cascadeDeleter) takeCalls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := d.calls
	d.calls = nil
	return calls
}

type cascadeHarness struct {
	projects          *projectrepo.ProjectRepository
	tasks             *projectrepo.DeletionTaskRepository
	cascade           *project.DeletionCascade
	deleter           *cascadeDeleter
	authz             *iamauthz.Service
	notificationsPool *pgxpool.Pool
	auditPolicies     *auditrepo.RetentionPolicyRepository
	user              rbac.Principal
	project           projectrepo.Project
	now               time.Time
}

// archiveEnabled reports whether projectID's audit archive is on, read from
// Audit Log Service's Postgres.
func (h *cascadeHarness) archiveEnabled(t *testing.T, projectID string) bool {
	t.Helper()
	p, err := h.auditPolicies.Get(context.Background(), projectID)
	if err != nil {
		t.Fatalf("get audit policy of %s: %v", projectID, err)
	}
	return p.ArchiveEnabled
}

// notificationCount returns how many notification_events rows belong to
// projectID, read straight from Notification Service's Postgres.
func (h *cascadeHarness) notificationCount(t *testing.T, projectID string) int {
	t.Helper()
	var n int
	if err := h.notificationsPool.QueryRow(context.Background(),
		`SELECT count(*) FROM notification_events WHERE project_id = $1`, projectID).Scan(&n); err != nil {
		t.Fatalf("count notifications of %s: %v", projectID, err)
	}
	return n
}

// notificationChildRows returns how many notification_recipients plus
// notification_reads rows reference eventID.
func (h *cascadeHarness) notificationChildRows(t *testing.T, eventID string) int {
	t.Helper()
	var n int
	if err := h.notificationsPool.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM notification_recipients WHERE notification_event_id = $1)
		     + (SELECT count(*) FROM notification_reads WHERE notification_event_id = $1)`,
		eventID).Scan(&n); err != nil {
		t.Fatalf("count child rows of %s: %v", eventID, err)
	}
	return n
}

// seedNotification stores a PROJECT-scope notification, fanned out to the
// harness user and already read by them, so the cascade has events,
// recipients and reads to remove.
func seedNotification(t *testing.T, pool *pgxpool.Pool, eventID, projectID string) {
	t.Helper()
	ctx := context.Background()
	events := notificationrepo.NewEventRepository(pool)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID:            eventID,
		EventType:     "build.completed",
		SourceService: "build",
		Scope:         "PROJECT",
		ProjectID:     &projectID,
		OccurredAt:    time.Now().UTC(),
		Payload:       `{}`,
	}}); err != nil {
		t.Fatalf("seed notification %s: %v", eventID, err)
	}
	if err := notificationrepo.NewRecipientRepository(pool).AddRecipients(ctx, eventID, []string{cascadeUserID}); err != nil {
		t.Fatalf("seed recipient of %s: %v", eventID, err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO notification_reads (recipient_id, notification_event_id, read_at) VALUES ($1, $2, now())`,
		cascadeUserID, eventID); err != nil {
		t.Fatalf("seed read of %s: %v", eventID, err)
	}
}

func (h *cascadeHarness) tick(t *testing.T) {
	t.Helper()
	if err := h.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
}

func (h *cascadeHarness) state(t *testing.T) projectrepo.ProjectState {
	t.Helper()
	p, err := h.projects.Get(context.Background(), h.project.ID)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}
	return p.State
}

func (h *cascadeHarness) allowed(t *testing.T) bool {
	t.Helper()
	ok, err := h.authz.CheckPermission(context.Background(), h.project.ID, h.user, project.PermissionProjectRead)
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	return ok
}

// newCascadeHarness wires the real DeletionCascade to a real Project Service
// Postgres (Project, tasks, advisory lock, enablements) and real IAM
// (Postgres + Valkey) for the last stage. Time is driven through h.now.
func newCascadeHarness(t *testing.T) *cascadeHarness {
	t.Helper()
	ctx := context.Background()

	iamPool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(iamPool)
	roleRepo := repo.NewRoleRepository(iamPool)
	roleBindingRepo := repo.NewRoleBindingRepository(iamPool)
	groupRepo := repo.NewGroupRepository(iamPool)
	permCache := cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	if err := catalog.RegisterCatalog(ctx, "project", project.PermissionSpecs, project.PredefinedRoleSpecs); err != nil {
		t.Fatalf("register project catalog: %v", err)
	}
	strategos, err := catalog.GetRoleByName(ctx, "strategos")
	if err != nil {
		t.Fatalf("get strategos role: %v", err)
	}

	projectPool := projectdbtest.NewPostgres(t)
	projects := projectrepo.NewProjectRepository(projectPool)
	created, err := projects.Create(ctx, "cascade-e2e", "creator", "org-1")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	user := rbac.Principal{Type: rbac.PrincipalUser, ID: cascadeUserID}
	if _, err := roleBindingRepo.Create(ctx, rbac.RoleBinding{ProjectID: created.ID, Principal: user, RoleID: strategos.ID}); err != nil {
		t.Fatalf("bind user: %v", err)
	}

	notificationsPool := notificationdbtest.NewPostgres(t)
	seedNotification(t, notificationsPool, "e-doomed", created.ID)
	seedNotification(t, notificationsPool, "e-other", cascadeOtherProjectID)

	auditPool := auditdbtest.NewPostgres(t)
	auditPolicies := auditrepo.NewRetentionPolicyRepository(auditPool)
	for _, id := range []string{created.ID, cascadeOtherProjectID} {
		unset, err := auditPolicies.Get(ctx, id)
		if err != nil {
			t.Fatalf("read audit policy %s: %v", id, err)
		}
		if _, err := auditPolicies.Upsert(ctx, auditrepo.RetentionPolicy{ProjectID: id, RetentionClass: "365d", ArchiveEnabled: true, ArchiveBucket: "audit-archive"}, unset); err != nil {
			t.Fatalf("seed audit policy %s: %v", id, err)
		}
	}

	h := &cascadeHarness{
		projects: projects,
		tasks:    projectrepo.NewDeletionTaskRepository(projectPool),
		deleter: &cascadeDeleter{
			iam:          admin.NewProjectDeletionService(noServiceAccounts{}, repo.NewProjectDataRepository(iamPool), permCache),
			notification: notification.NewServiceOperatorServer(nil, notificationrepo.NewEventRepository(notificationsPool)),
			audit:        audit.NewServiceOperatorServer(auditPolicies, auditrepo.NewArchiveLocker(auditPool)),
			failing:      map[string]bool{},
		},
		authz: iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo,
			iamauthz.WithEffectivePermissionsCache(permCache)),
		notificationsPool: notificationsPool,
		auditPolicies:     auditPolicies,
		user:              user,
		project:           created,
		// Task backoff compares this clock with updated_at, which Postgres
		// stamps from the real clock; a fixed date would fall behind it.
		now: time.Now().UTC(),
	}
	h.cascade = project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects:    projects,
		Tasks:       h.tasks,
		Registry:    cascadeRegistry{},
		Enablements: projectrepo.NewServiceEnablementRepository(projectPool),
		Deleter:     h.deleter,
		Locker:      projectrepo.NewDeletionLocker(projectPool),
		Now:         func() time.Time { return h.now },
	})
	return h
}

// requestDeletionAndExpireGracePeriod requests deletion and moves the clock
// past the grace period, so the next Tick starts the cascade.
func (h *cascadeHarness) requestDeletionAndExpireGracePeriod(t *testing.T) {
	t.Helper()
	if err := h.projects.RequestDeletion(context.Background(), h.project.ID, h.now); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	h.now = h.now.Add(project.DeletionGracePeriod + time.Minute)
}

func sameServices(a, b []string) bool {
	as, bs := map[string]bool{}, map[string]bool{}
	for _, s := range a {
		as[s] = true
	}
	for _, s := range b {
		bs[s] = true
	}
	return reflect.DeepEqual(as, bs)
}

// TestProjectDeletionCascade_RunsServicesInReverseDependencyOrderAndIAMLast
// covers docs/todo/project-service-implementation-todo.md 8d's e2e item (ADR-0074):
// after the grace period, services are called stage by stage - dependents
// before their dependencies, IAM last - and only then is the Project
// tombstoned and its IAM data gone.
func TestProjectDeletionCascade_RunsServicesInReverseDependencyOrderAndIAMLast(t *testing.T) {
	h := newCascadeHarness(t)
	if !h.allowed(t) {
		t.Fatal("before deletion: user should be allowed")
	}
	h.requestDeletionAndExpireGracePeriod(t)

	if got := h.notificationCount(t, h.project.ID); got != 1 {
		t.Fatalf("before deletion: project has %d notifications, want 1", got)
	}
	if !h.archiveEnabled(t, h.project.ID) {
		t.Fatal("before deletion: the project's audit archive should be enabled")
	}
	wantStages := [][]string{
		{"release", notificationServiceName, auditServiceName},
		{"build"},
		{"application", "registry", "storage"},
		{iamServiceName},
	}
	for i, want := range wantStages {
		h.tick(t)
		if got := h.deleter.takeCalls(); !sameServices(got, want) {
			t.Fatalf("stage %d: called %v, want %v", i, got, want)
		}
		if i < len(wantStages)-1 && h.state(t) != projectrepo.StateDeleting {
			t.Fatalf("stage %d: state = %s, want DELETING until the last stage", i, h.state(t))
		}
	}

	if got := h.state(t); got != projectrepo.StateDeleted {
		t.Errorf("state after the last stage = %s, want DELETED", got)
	}
	if h.allowed(t) {
		t.Error("IAM's RoleBindings survived the cascade: CheckPermission still allows")
	}
	if got := h.notificationCount(t, h.project.ID); got != 0 {
		t.Errorf("the deleted Project still has %d notifications, want 0", got)
	}
	if got := h.notificationCount(t, cascadeOtherProjectID); got != 1 {
		t.Errorf("another Project has %d notifications, want 1 (the cascade must not touch it)", got)
	}
	if got := h.notificationChildRows(t, "e-doomed"); got != 0 {
		t.Errorf("the deleted Project's notification still has %d recipient/read rows, want 0", got)
	}
	if got := h.notificationChildRows(t, "e-other"); got != 2 {
		t.Errorf("another Project's notification has %d recipient/read rows, want 2 (one recipient, one read)", got)
	}

	// Audit stops archiving the deleted Project (its events age out by their
	// retention class instead) and leaves other Projects' archive settings be.
	if h.archiveEnabled(t, h.project.ID) {
		t.Error("the deleted Project's audit archive is still enabled, want off")
	}
	if !h.archiveEnabled(t, cascadeOtherProjectID) {
		t.Error("another Project's audit archive was turned off, want untouched")
	}

	// A notification that reaches Notification Service only after the cascade
	// (a source's in-flight ingest, or a resend) must not resurrect the
	// Project's notifications.
	lateProjectID := h.project.ID
	outcomes, err := notificationrepo.NewEventRepository(h.notificationsPool).CreateBatch(context.Background(), []notificationrepo.Event{{
		ID: "e-late", EventType: "build.completed", SourceService: "build", Scope: "PROJECT",
		ProjectID: &lateProjectID, OccurredAt: time.Now().UTC(), Payload: `{}`,
	}})
	if err != nil {
		t.Fatalf("late CreateBatch: %v", err)
	}
	if len(outcomes) != 1 || outcomes[0] != notificationrepo.EventDropped {
		t.Errorf("late event outcome = %v, want [EventDropped]", outcomes)
	}
	if got := h.notificationCount(t, h.project.ID); got != 0 {
		t.Errorf("a late event resurrected %d notifications of the deleted Project, want 0", got)
	}
}

// TestProjectDeletionCascade_FailedServiceHoldsTheProjectInDeleting covers the
// e2e item's second part: a service that keeps failing ends up FAILED, holds
// later stages (IAM, so the Project's access data survives) back and leaves
// the Project DELETING - until an operator skips the task.
func TestProjectDeletionCascade_FailedServiceHoldsTheProjectInDeleting(t *testing.T) {
	h := newCascadeHarness(t)
	ctx := context.Background()
	h.deleter.setFailing("storage", true)
	h.requestDeletionAndExpireGracePeriod(t)

	// Act: drive past release and build, through storage's attempts, and then
	// a few more ticks in which a wrongly released IAM stage would run.
	const stagesBeforeStorage, extraTicks = 2, 3
	for range stagesBeforeStorage + project.MaxDeletionAttempts + extraTicks {
		h.tick(t)
		h.now = h.now.Add(cascadeStepBeyondBackoff)
	}

	// Assert: storage FAILED, IAM never called, Project still DELETING.
	tasks, err := h.tasks.ListTasks(ctx, h.project.ID)
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	states := map[string]project.TaskState{}
	for _, task := range tasks {
		states[task.ServiceName] = task.State
	}
	if states["storage"] != project.TaskFailed {
		t.Fatalf("storage task = %s, want FAILED (all: %v)", states["storage"], states)
	}
	if states[iamServiceName] == project.TaskDone {
		t.Error("IAM task ran although storage FAILED")
	}
	if got := h.state(t); got != projectrepo.StateDeleting {
		t.Errorf("state = %s, want DELETING while a task is FAILED", got)
	}
	if !h.allowed(t) {
		t.Error("IAM data was deleted although the cascade is held back at storage")
	}

	// Act: the operator skips the failed task; the cascade finishes.
	if err := h.tasks.SkipFailedTask(ctx, h.project.ID, "storage", "operator-1", "e2e skip"); err != nil {
		t.Fatalf("SkipFailedTask: %v", err)
	}
	h.deleter.setFailing("storage", false)
	h.deleter.takeCalls()
	h.tick(t)
	if got := h.deleter.takeCalls(); !reflect.DeepEqual(got, []string{iamServiceName}) {
		t.Errorf("after skip: called %v, want only IAM (storage is SKIPPED)", got)
	}
	if got := h.state(t); got != projectrepo.StateDeleted {
		t.Errorf("state after skip and IAM = %s, want DELETED", got)
	}
}

// TestProjectDeletionCascade_UndeleteWithinGracePeriodRestoresActive covers the
// e2e item's third part: UndeleteProject during the grace period returns the
// Project to ACTIVE and the cascade never calls a service, even after the
// original deadline passes.
func TestProjectDeletionCascade_UndeleteWithinGracePeriodRestoresActive(t *testing.T) {
	h := newCascadeHarness(t)
	ctx := context.Background()
	if err := h.projects.RequestDeletion(ctx, h.project.ID, h.now); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}

	// Within the grace period nothing happens.
	h.now = h.now.Add(project.DeletionGracePeriod - time.Hour)
	h.tick(t)
	if got := h.deleter.takeCalls(); len(got) != 0 {
		t.Fatalf("inside the grace period: called %v, want none", got)
	}

	// Act: undelete, then let the original deadline pass.
	if err := h.projects.Undelete(ctx, h.project.ID); err != nil {
		t.Fatalf("Undelete: %v", err)
	}
	h.now = h.now.Add(2 * time.Hour)
	h.tick(t)

	// Assert.
	if got := h.state(t); got != projectrepo.StateActive {
		t.Errorf("state = %s, want ACTIVE", got)
	}
	if got := h.deleter.takeCalls(); len(got) != 0 {
		t.Errorf("after undelete: called %v, want none", got)
	}
	if !h.allowed(t) {
		t.Error("Undelete must leave the Project's IAM data intact")
	}
	if got := h.notificationCount(t, h.project.ID); got != 1 {
		t.Errorf("Undelete must leave the Project's notifications intact, have %d, want 1", got)
	}
	if !h.archiveEnabled(t, h.project.ID) {
		t.Error("Undelete must leave the Project's audit archive enabled")
	}
	if err := h.projects.Undelete(ctx, h.project.ID); !errors.Is(err, projectrepo.ErrInvalidState) {
		t.Errorf("Undelete of an ACTIVE project = %v, want ErrInvalidState", err)
	}
}
