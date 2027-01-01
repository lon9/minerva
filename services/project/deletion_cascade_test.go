package project_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/svcgraph"
	"github.com/lon9/minerva/services/project"
)

const cascadeProjectID = "proj-1"

var cascadeNow = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// memProjectStore is an in-memory project lifecycle store.
type memProjectStore struct {
	mu       sync.Mutex
	projects map[string]*projectrepo.Project
}

func newMemProjectStore(ps ...projectrepo.Project) *memProjectStore {
	m := &memProjectStore{projects: map[string]*projectrepo.Project{}}
	for i := range ps {
		p := ps[i]
		m.projects[p.ID] = &p
	}
	return m
}

func (m *memProjectStore) ListDeletionExpired(_ context.Context, cutoff time.Time) ([]projectrepo.Project, error) {
	return m.filter(func(p *projectrepo.Project) bool {
		return p.State == projectrepo.StateDeleteRequested && p.DeleteRequestedAt != nil && !p.DeleteRequestedAt.After(cutoff)
	}), nil
}

func (m *memProjectStore) ListDeleting(context.Context) ([]projectrepo.Project, error) {
	return m.filter(func(p *projectrepo.Project) bool { return p.State == projectrepo.StateDeleting }), nil
}

func (m *memProjectStore) MarkDeleting(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projects[id].State = projectrepo.StateDeleting
	return nil
}

func (m *memProjectStore) MarkDeleted(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projects[id].State = projectrepo.StateDeleted
	return nil
}

func (m *memProjectStore) state(id string) projectrepo.ProjectState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.projects[id].State
}

func (m *memProjectStore) filter(keep func(*projectrepo.Project) bool) []projectrepo.Project {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []projectrepo.Project
	for _, p := range m.projects {
		if keep(p) {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// memTaskStore is an in-memory project_deletion_tasks table.
type memTaskStore struct {
	mu    sync.Mutex
	tasks map[string]*project.DeletionTask // key: projectID/service
	now   func() time.Time
}

func newMemTaskStore(now func() time.Time) *memTaskStore {
	return &memTaskStore{tasks: map[string]*project.DeletionTask{}, now: now}
}

func (m *memTaskStore) EnsureTasks(_ context.Context, projectID string, services []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range services {
		k := projectID + "/" + s
		if _, ok := m.tasks[k]; !ok {
			m.tasks[k] = &project.DeletionTask{ProjectID: projectID, ServiceName: s, State: project.TaskPending, UpdatedAt: m.now()}
		}
	}
	return nil
}

func (m *memTaskStore) ListTasks(_ context.Context, projectID string) ([]project.DeletionTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []project.DeletionTask
	for _, t := range m.tasks {
		if t.ProjectID == projectID {
			out = append(out, *t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServiceName < out[j].ServiceName })
	return out, nil
}

func (m *memTaskStore) UpdateTask(_ context.Context, projectID, service string, state project.TaskState, attempts int, lastError string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[projectID+"/"+service]
	t.State, t.Attempts, t.LastError, t.UpdatedAt = state, attempts, lastError, m.now()
	switch {
	case state != project.TaskInProgress:
		t.InProgressSince = nil
	case t.InProgressSince == nil:
		since := m.now()
		t.InProgressSince = &since
	}
	return nil
}

func (m *memTaskStore) task(service string) project.DeletionTask {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *m.tasks[cascadeProjectID+"/"+service]
}

func (m *memTaskStore) states() map[string]project.TaskState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]project.TaskState{}
	for _, t := range m.tasks {
		out[t.ServiceName] = t.State
	}
	return out
}

// scriptedDeleter answers OnProjectDeleted per endpoint from a script, and
// records every call.
type scriptedDeleter struct {
	mu    sync.Mutex
	calls []string
	// clusters are the cluster IDs the calls named.
	clusters []string
	answer   map[string]project.DeletionResult
	err      map[string]error
}

func (d *scriptedDeleter) OnProjectDeleted(_ context.Context, endpoint, _, clusterID string) (project.DeletionResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, endpoint)
	d.clusters = append(d.clusters, clusterID)
	if e := d.err[endpoint]; e != nil {
		return project.DeletionResult{}, e
	}
	if r, ok := d.answer[endpoint]; ok {
		return r, nil
	}
	return project.DeletionResult{Status: project.DeletionDone}, nil
}

func (d *scriptedDeleter) takeCalls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := append([]string(nil), d.calls...)
	sort.Strings(out)
	d.calls = nil
	return out
}

type noLocker struct{ held bool }

func (l noLocker) TryLock(context.Context) (func(), bool, error) {
	if l.held {
		return nil, false, nil
	}
	return func() {}, true, nil
}

// cascadeRegistry is ADR-0076's graph. notification does not handle project
// deletion yet.
func cascadeRegistry() fakeRegistry {
	iam := hardEdge("iam")
	svc := func(name string, optIn, handles bool, deps ...svcgraph.Edge) project.RegisteredService {
		return project.RegisteredService{Name: name, Endpoint: "ep-" + name, OptIn: optIn, HandlesProjectDeletion: handles, DependsOn: deps}
	}
	return fakeRegistry{services: []project.RegisteredService{
		svc("iam", false, true),
		svc("notification", false, false, iam),
		svc("application", true, true, iam),
		svc("registry", true, true, iam),
		svc("storage", true, true, iam),
		// build -> storage is SOFT (tarball sources, ADR-0076): it only orders deletion.
		svc("build", true, true, iam, hardEdge("application"), hardEdge("registry"), svcgraph.Edge{To: "storage", Kind: svcgraph.Soft}),
		svc("release", true, true, iam, hardEdge("application"), hardEdge("build")),
	}}
}

type cascadeFixture struct {
	projects *memProjectStore
	tasks    *memTaskStore
	deleter  *scriptedDeleter
	events   *fakeNotificationRecorder
	clock    *time.Time
	cascade  *project.DeletionCascade
}

func newCascadeFixture(t *testing.T, enabled []string, ps ...projectrepo.Project) *cascadeFixture {
	t.Helper()
	return newCascadeFixtureWithRegistry(t, cascadeRegistry(), enabled, ps...)
}

func newCascadeFixtureWithRegistry(t *testing.T, reg fakeRegistry, enabled []string, ps ...projectrepo.Project) *cascadeFixture {
	t.Helper()
	clock := cascadeNow
	f := &cascadeFixture{
		projects: newMemProjectStore(ps...),
		deleter:  &scriptedDeleter{answer: map[string]project.DeletionResult{}, err: map[string]error{}},
		events:   &fakeNotificationRecorder{},
		clock:    &clock,
	}
	now := func() time.Time { return *f.clock }
	f.tasks = newMemTaskStore(now)
	f.cascade = project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects:    f.projects,
		Tasks:       f.tasks,
		Registry:    reg,
		Enablements: newMemEnablementRepo(enabled...),
		Deleter:     f.deleter,
		Events:      f.events,
		Locker:      noLocker{},
		Now:         now,
	})
	return f
}

func deletingProject() projectrepo.Project {
	return projectrepo.Project{ID: cascadeProjectID, State: projectrepo.StateDeleting}
}

func TestDeletionCascade_MovesAnExpiredRequestToDeletingAndAnnouncesIt(t *testing.T) {
	// Arrange: requested 31 days ago (grace period 30 days); a second project is still inside it.
	old := cascadeNow.Add(-31 * 24 * time.Hour)
	recent := cascadeNow.Add(-1 * 24 * time.Hour)
	f := newCascadeFixture(t, nil,
		projectrepo.Project{ID: "old", State: projectrepo.StateDeleteRequested, DeleteRequestedAt: &old},
		projectrepo.Project{ID: "recent", State: projectrepo.StateDeleteRequested, DeleteRequestedAt: &recent},
	)
	// Keep the cascade running so the project is observably DELETING after the tick.
	f.deleter.answer["ep-iam"] = project.DeletionResult{Status: project.DeletionInProgress}

	// Act
	if err := f.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	// Assert
	if f.projects.state("old") != projectrepo.StateDeleting || f.projects.state("recent") != projectrepo.StateDeleteRequested {
		t.Fatalf("states: old=%s recent=%s, want DELETING and DELETE_REQUESTED", f.projects.state("old"), f.projects.state("recent"))
	}
	want := platformevents.Event{EventType: "project.deleting", Scope: platformevents.ScopeProject, Severity: platformevents.SeverityWarning, ProjectID: "old"}
	if len(f.events.Events) != 1 || f.events.Events[0] != want {
		t.Fatalf("events = %+v, want exactly %+v", f.events.Events, want)
	}
}

func TestDeletionCascade_SnapshotsOnlyDeletionHandlingAlwaysOnAndEnabledOptInServices(t *testing.T) {
	// Arrange: storage and release are OPT_IN but not enabled for this project; notification does not handle deletion.
	f := newCascadeFixture(t, []string{"application", "registry", "build"}, deletingProject())

	// Act
	if err := f.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	// Assert
	got := f.tasks.states()
	for _, name := range []string{"iam", "application", "registry", "build"} {
		if _, ok := got[name]; !ok {
			t.Errorf("missing task for %q", name)
		}
	}
	for _, name := range []string{"storage", "release", "notification"} {
		if _, ok := got[name]; ok {
			t.Errorf("unexpected task for %q", name)
		}
	}
}

// A service that works inside resources another service owns (Function, in the
// Environments Application owns) declares that owner as a CLEANUP dependency, so the
// owner's OnProjectDeleted still removes them when the owner itself was never enabled
// for the Project - found on the kind stack, where a Function-only Project kept its
// Environment and Namespace after deletion.
func TestDeletionCascade_SnapshotsACleanupDependencyOfAnEnabledServiceEvenWhenNotEnabled(t *testing.T) {
	// Arrange: function is enabled, application is not; function -> application is CLEANUP.
	reg := cascadeRegistry()
	reg.services = append(reg.services, project.RegisteredService{
		Name: "function", Endpoint: "ep-function", OptIn: true, HandlesProjectDeletion: false,
		DependsOn: []svcgraph.Edge{hardEdge("iam"), {To: "application", Kind: svcgraph.Cleanup}},
	})
	f := newCascadeFixtureWithRegistry(t, reg, []string{"function"}, deletingProject())

	// Act
	if err := f.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	// Assert: application is cleaned up although it was not enabled; unrelated opt-in services are not.
	got := f.tasks.states()
	if _, ok := got["application"]; !ok {
		t.Errorf("missing task for application, tasks = %v", got)
	}
	for _, name := range []string{"storage", "registry", "release"} {
		if _, ok := got[name]; ok {
			t.Errorf("unexpected task for %q", name)
		}
	}
}

func TestDeletionCascade_DoesNotSnapshotACleanupTargetWhenNoOwnerIsEnabled(t *testing.T) {
	// Arrange: function declares the CLEANUP edge but is not enabled for this project.
	reg := cascadeRegistry()
	reg.services = append(reg.services, project.RegisteredService{
		Name: "function", Endpoint: "ep-function", OptIn: true,
		DependsOn: []svcgraph.Edge{hardEdge("iam"), {To: "application", Kind: svcgraph.Cleanup}},
	})
	f := newCascadeFixtureWithRegistry(t, reg, nil, deletingProject())

	// Act
	if err := f.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	// Assert
	if _, ok := f.tasks.states()["application"]; ok {
		t.Error("application must not be called for a project that never used a service depending on it")
	}
}

func TestDeletionCascade_RunsStagesInDependencyOrderAndSameStageServicesTogether(t *testing.T) {
	// Arrange: release -> build -> {application, registry, storage} -> iam
	f := newCascadeFixture(t, []string{"application", "registry", "storage", "build", "release"}, deletingProject())
	ctx := context.Background()
	var rounds [][]string

	// Act: tick until the project is DELETED (bounded).
	for i := 0; i < 10 && f.projects.state(cascadeProjectID) != projectrepo.StateDeleted; i++ {
		if err := f.cascade.Tick(ctx); err != nil {
			t.Fatalf("Tick: %v", err)
		}
		if calls := f.deleter.takeCalls(); len(calls) > 0 {
			rounds = append(rounds, calls)
		}
	}

	// Assert
	want := [][]string{{"ep-release"}, {"ep-build"}, {"ep-application", "ep-registry", "ep-storage"}, {"ep-iam"}}
	if !reflect.DeepEqual(rounds, want) {
		t.Fatalf("call rounds = %v, want %v", rounds, want)
	}
	if f.projects.state(cascadeProjectID) != projectrepo.StateDeleted {
		t.Fatalf("state = %s, want DELETED once every task is DONE", f.projects.state(cascadeProjectID))
	}
}

func TestDeletionCascade_KeepsPollingAServiceThatReportsInProgressAndHoldsBackLaterStages(t *testing.T) {
	// Arrange: build answers IN_PROGRESS; application (a later stage) must wait.
	f := newCascadeFixture(t, []string{"application", "build"}, deletingProject())
	f.deleter.answer["ep-build"] = project.DeletionResult{Status: project.DeletionInProgress}
	ctx := context.Background()

	// Act
	_ = f.cascade.Tick(ctx)
	_ = f.cascade.Tick(ctx)

	// Assert
	if got := f.tasks.task("build").State; got != project.TaskInProgress {
		t.Fatalf("build = %s, want IN_PROGRESS", got)
	}
	if got := f.tasks.task("application").State; got != project.TaskPending {
		t.Fatalf("application = %s, want PENDING (held back by build)", got)
	}
	if calls := f.deleter.takeCalls(); !reflect.DeepEqual(calls, []string{"ep-build", "ep-build"}) {
		t.Fatalf("calls = %v, want build polled on every tick and nothing else", calls)
	}
}

func TestDeletionCascade_FailsATaskThatStaysInProgressPastTheLimitAndAlertsOnce(t *testing.T) {
	// Arrange: build keeps answering IN_PROGRESS (e.g. a Namespace stuck Terminating).
	f := newCascadeFixture(t, []string{"application", "build"}, deletingProject())
	f.deleter.answer["ep-build"] = project.DeletionResult{Status: project.DeletionInProgress}
	ctx := context.Background()
	_ = f.cascade.Tick(ctx)

	// Act: polling within the limit keeps it IN_PROGRESS, past the limit fails it.
	*f.clock = f.clock.Add(project.MaxDeletionInProgress - time.Minute)
	_ = f.cascade.Tick(ctx)
	stillRunning := f.tasks.task("build").State
	*f.clock = f.clock.Add(2 * time.Minute)
	_ = f.cascade.Tick(ctx)
	_ = f.cascade.Tick(ctx)

	// Assert
	if stillRunning != project.TaskInProgress {
		t.Fatalf("build = %s before the limit, want IN_PROGRESS", stillRunning)
	}
	got := f.tasks.task("build")
	if got.State != project.TaskFailed || got.LastError == "" {
		t.Fatalf("build = %s (%q), want FAILED with a reason once IN_PROGRESS exceeds the limit", got.State, got.LastError)
	}
	if st := f.tasks.task("application").State; st != project.TaskPending {
		t.Fatalf("application = %s, want PENDING (held back by the FAILED task)", st)
	}
	failed := 0
	for _, e := range f.events.Events {
		if e.EventType == "project.deletion_failed" {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("project.deletion_failed events = %d, want exactly 1", failed)
	}
}

func TestDeletionCascade_RetriesAFailureWithBackoffThenMarksItFailedAtTheAttemptLimit(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, []string{"application"}, deletingProject())
	f.deleter.err["ep-application"] = errors.New("connection refused")
	ctx := context.Background()

	// Act / Assert: first failure -> attempts=1, still PENDING with the error recorded.
	_ = f.cascade.Tick(ctx)
	got := f.tasks.task("application")
	if got.State != project.TaskPending || got.Attempts != 1 || got.LastError == "" {
		t.Fatalf("after 1st failure: %+v, want PENDING attempts=1 with last_error", got)
	}
	// Within the backoff window the service is not called again.
	f.deleter.takeCalls()
	_ = f.cascade.Tick(ctx)
	if calls := f.deleter.takeCalls(); len(calls) != 0 {
		t.Fatalf("called %v inside the backoff window", calls)
	}
	// After the window each retry counts; the limit turns it into FAILED.
	for range project.MaxDeletionAttempts {
		*f.clock = f.clock.Add(24 * time.Hour)
		_ = f.cascade.Tick(ctx)
	}
	got = f.tasks.task("application")
	if got.State != project.TaskFailed || got.Attempts != project.MaxDeletionAttempts {
		t.Fatalf("after exhausting retries: %+v, want FAILED attempts=%d", got, project.MaxDeletionAttempts)
	}
	// FAILED blocks the later stage (iam) and keeps the project DELETING.
	if f.tasks.task("iam").State != project.TaskPending || f.projects.state(cascadeProjectID) != projectrepo.StateDeleting {
		t.Fatalf("iam=%s project=%s, want PENDING / DELETING while application is FAILED", f.tasks.task("iam").State, f.projects.state(cascadeProjectID))
	}
}

func TestDeletionCascade_AServiceReportingFailedCountsAsAFailedAttempt(t *testing.T) {
	f := newCascadeFixture(t, []string{"application"}, deletingProject())
	f.deleter.answer["ep-application"] = project.DeletionResult{Status: project.DeletionFailed, Reason: "bucket purge refused"}

	_ = f.cascade.Tick(context.Background())

	got := f.tasks.task("application")
	if got.Attempts != 1 || got.LastError != "bucket purge refused" {
		t.Fatalf("task = %+v, want attempts=1 last_error=%q", got, "bucket purge refused")
	}
}

func TestDeletionCascade_TruncatesAnOversizedFailureReasonBeforeStoringIt(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, []string{"application"}, deletingProject())
	f.deleter.answer["ep-application"] = project.DeletionResult{Status: project.DeletionFailed, Reason: strings.Repeat("x", 100_000)}

	// Act
	_ = f.cascade.Tick(context.Background())

	// Assert
	if got := f.tasks.task("application"); len(got.LastError) > project.MaxDeletionFailureReasonBytes {
		t.Fatalf("stored last_error is %d bytes, want <= %d", len(got.LastError), project.MaxDeletionFailureReasonBytes)
	}
}

func TestDeletionCascade_ASkippedTaskLetsLaterStagesProceedLikeDone(t *testing.T) {
	// Arrange: application was skipped by an operator; iam is next.
	f := newCascadeFixture(t, []string{"application"}, deletingProject())
	ctx := context.Background()
	_ = f.tasks.EnsureTasks(ctx, cascadeProjectID, []string{"application", "iam"})
	_ = f.tasks.UpdateTask(ctx, cascadeProjectID, "application", project.TaskSkipped, 5, "operator skipped: stuck")

	// Act
	_ = f.cascade.Tick(ctx)

	// Assert
	if calls := f.deleter.takeCalls(); !reflect.DeepEqual(calls, []string{"ep-iam"}) {
		t.Fatalf("calls = %v, want only iam", calls)
	}
	if f.projects.state(cascadeProjectID) != projectrepo.StateDeleted {
		t.Fatalf("state = %s, want DELETED (SKIPPED counts as terminal)", f.projects.state(cascadeProjectID))
	}
}

func TestDeletionCascade_DoesNothingWhenAnotherInstanceHoldsTheLock(t *testing.T) {
	old := cascadeNow.Add(-31 * 24 * time.Hour)
	f := newCascadeFixture(t, nil, projectrepo.Project{ID: "old", State: projectrepo.StateDeleteRequested, DeleteRequestedAt: &old})
	locked := project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects: f.projects, Tasks: f.tasks, Registry: cascadeRegistry(), Enablements: newMemEnablementRepo(),
		Deleter: f.deleter, Events: f.events, Locker: noLocker{held: true}, Now: func() time.Time { return cascadeNow },
	})

	if err := locked.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if f.projects.state("old") != projectrepo.StateDeleteRequested {
		t.Fatal("a Tick without the lock changed project state")
	}
}

// countingLocker counts TryLock calls so a test can see how often the loop ticks.
type countingLocker struct {
	calls chan struct{}
}

func (l countingLocker) TryLock(context.Context) (func(), bool, error) {
	select {
	case l.calls <- struct{}{}:
	default:
	}
	return func() {}, true, nil
}

func TestDeletionCascade_RunTicksRepeatedlyUntilTheContextIsCancelled(t *testing.T) {
	// Arrange
	locker := countingLocker{calls: make(chan struct{}, 16)}
	c := project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects: newMemProjectStore(), Tasks: newMemTaskStore(time.Now), Registry: cascadeRegistry(), Enablements: newMemEnablementRepo(),
		Deleter: &scriptedDeleter{}, Events: &fakeNotificationRecorder{}, Locker: locker,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Act
	go func() { c.Run(ctx, 5*time.Millisecond, nil); close(done) }()
	for i := range 3 {
		select {
		case <-locker.calls:
		case <-time.After(2 * time.Second):
			t.Fatalf("Run ticked only %d times within 2s", i)
		}
	}
	cancel()

	// Assert
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
}

type failingLocker struct{ calls chan struct{} }

func (l failingLocker) TryLock(context.Context) (func(), bool, error) {
	select {
	case l.calls <- struct{}{}:
	default:
	}
	return nil, false, errors.New("db down")
}

func TestDeletionCascade_RunKeepsGoingAfterATickFails(t *testing.T) {
	locker := failingLocker{calls: make(chan struct{}, 16)}
	c := project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects: newMemProjectStore(), Tasks: newMemTaskStore(time.Now), Registry: cascadeRegistry(), Enablements: newMemEnablementRepo(),
		Deleter: &scriptedDeleter{}, Events: &fakeNotificationRecorder{}, Locker: locker,
	})
	ctx := t.Context()

	go c.Run(ctx, 5*time.Millisecond, nil)

	for i := range 2 {
		select {
		case <-locker.calls:
		case <-time.After(2 * time.Second):
			t.Fatalf("Run stopped after a failed Tick (only %d ticks)", i)
		}
	}
}

func TestDeletionCascade_NotifiesOperatorsOnceWhenATaskExhaustsItsRetries(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, []string{"application"}, deletingProject())
	f.deleter.err["ep-application"] = errors.New("connection refused")
	ctx := context.Background()

	// Act: every failed attempt before the limit stays quiet; the last one escalates.
	for i := range project.MaxDeletionAttempts {
		*f.clock = f.clock.Add(24 * time.Hour)
		_ = f.cascade.Tick(ctx)
		if i < project.MaxDeletionAttempts-1 && len(f.events.Events) != 0 {
			t.Fatalf("attempt %d published %+v before the retry limit", i+1, f.events.Events)
		}
	}
	// A FAILED task is no longer called, so further ticks must not repeat the alert.
	*f.clock = f.clock.Add(24 * time.Hour)
	_ = f.cascade.Tick(ctx)

	// Assert
	want := platformevents.Event{
		EventType: "project.deletion_failed",
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityError,
		ProjectID: cascadeProjectID,
		Payload:   `{"service_name":"application","reason":"connection refused"}`,
	}
	if len(f.events.Events) != 1 || f.events.Events[0] != want {
		t.Fatalf("events = %+v, want exactly %+v", f.events.Events, want)
	}
}

func wantCascadeAuditEvent(projectID, action string) auditlog.Event {
	return auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      "project-service",
		Action:       action,
		ResourceType: "project",
		ResourceID:   projectID,
		Outcome:      auditlog.OutcomeSuccess,
	}
}

func TestDeletionCascade_AuditsTheGracePeriodExpiry(t *testing.T) {
	// Arrange
	old := cascadeNow.Add(-31 * 24 * time.Hour)
	f := newCascadeFixture(t, nil,
		projectrepo.Project{ID: "old", State: projectrepo.StateDeleteRequested, DeleteRequestedAt: &old},
	)
	audit := &fakeAuditRecorder{}
	f.cascade = f.cascadeWithAudit(audit)
	f.deleter.answer["ep-iam"] = project.DeletionResult{Status: project.DeletionInProgress}

	// Act
	if err := f.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	// Assert
	want := wantCascadeAuditEvent("old", "project.projects.deletionStarted")
	if len(audit.Events) != 1 || audit.Events[0] != want {
		t.Fatalf("audit events = %+v, want exactly %+v", audit.Events, want)
	}
}

func TestDeletionCascade_AuditsCompletionOnceWhenTheProjectIsTombstoned(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, nil, deletingProject())
	audit := &fakeAuditRecorder{}
	f.cascade = f.cascadeWithAudit(audit)
	ctx := context.Background()

	// Act: tick past completion; the extra ticks must not repeat the event.
	for range 10 {
		if err := f.cascade.Tick(ctx); err != nil {
			t.Fatalf("Tick: %v", err)
		}
	}

	// Assert
	want := wantCascadeAuditEvent(cascadeProjectID, "project.projects.deleted")
	if f.projects.state(cascadeProjectID) != projectrepo.StateDeleted {
		t.Fatalf("state = %s, want DELETED", f.projects.state(cascadeProjectID))
	}
	if len(audit.Events) != 1 || audit.Events[0] != want {
		t.Fatalf("audit events = %+v, want exactly %+v", audit.Events, want)
	}
}

// cascadeWithAudit rebuilds the fixture's cascade with an audit recorder.
func (f *cascadeFixture) cascadeWithAudit(rec auditlog.Recorder) *project.DeletionCascade {
	now := func() time.Time { return *f.clock }
	return project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects:    f.projects,
		Tasks:       f.tasks,
		Registry:    cascadeRegistry(),
		Enablements: newMemEnablementRepo(),
		Deleter:     f.deleter,
		Events:      f.events,
		Audit:       rec,
		Locker:      noLocker{},
		Now:         now,
	})
}

// A service whose registration was dropped while a Project still had it enabled would
// otherwise be left out of the snapshot and the Project tombstoned with its resources
// behind (INV-12). The cascade holds the Project in DELETING instead (fail closed).
func TestDeletionCascade_HoldsAProjectWhoseEnabledServiceIsNoLongerRegistered(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, []string{"ghost"}, deletingProject())
	ctx := context.Background()

	// Act
	var err error
	for range 10 {
		err = f.cascade.Tick(ctx)
	}

	// Assert
	if err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("Tick error = %v, want it to name the unregistered service ghost", err)
	}
	if got := f.projects.state(cascadeProjectID); got != projectrepo.StateDeleting {
		t.Fatalf("state = %s, want DELETING while ghost is unregistered", got)
	}
}

func TestDeletionCascade_TellsEachServiceTheProjectsCluster(t *testing.T) {
	// Arrange
	p := deletingProject()
	p.ClusterID = "c1"
	f := newCascadeFixture(t, []string{"application"}, p)

	// Act
	if err := f.cascade.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	// Assert
	if len(f.deleter.clusters) == 0 || slices.ContainsFunc(f.deleter.clusters, func(id string) bool { return id != "c1" }) {
		t.Errorf("clusters named = %v, want only c1", f.deleter.clusters)
	}
}
