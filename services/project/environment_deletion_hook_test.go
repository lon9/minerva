package project_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

type fakeEnablementLister struct {
	enabled []projectrepo.ServiceEnablement
	err     error
}

func (f *fakeEnablementLister) ListEverEnabled(context.Context, string) ([]string, error) {
	var names []string
	for _, e := range f.enabled {
		names = append(names, e.ServiceName)
	}
	return names, f.err
}

type recordingResolver struct {
	endpoint string
	err      error
	gotName  string
}

func (f *recordingResolver) ResolveEndpoint(_ context.Context, name string) (string, error) {
	f.gotName = name
	return f.endpoint, f.err
}

// namedResolver answers "<service>:9000", so a test can tell which service was notified.
type namedResolver struct{}

func (namedResolver) ResolveEndpoint(_ context.Context, name string) (string, error) {
	return name + ":9000", nil
}

type fakeEnvironmentDeletedNotifier struct {
	err                                         error
	calls                                       int
	endpoints                                   []string
	gotEndpoint, gotEnvironmentID, gotProjectID string
	gotClusterID                                string
}

func (f *fakeEnvironmentDeletedNotifier) NotifyEnvironmentDeleted(_ context.Context, endpoint, environmentID, projectID, clusterID string) error {
	f.calls++
	f.gotClusterID = clusterID
	f.endpoints = append(f.endpoints, endpoint)
	f.gotEndpoint, f.gotEnvironmentID, f.gotProjectID = endpoint, environmentID, projectID
	return f.err
}

func enabledApplication() []projectrepo.ServiceEnablement {
	return []projectrepo.ServiceEnablement{{ServiceName: "iam"}, {ServiceName: "application"}}
}

func TestEnvironmentDeletionHook_NotifiesApplicationWhenEnabled(t *testing.T) {
	// Arrange
	resolver := &recordingResolver{endpoint: "app:9000"}
	notifier := &fakeEnvironmentDeletedNotifier{}
	hook := project.NewEnvironmentDeletionHook(&fakeEnablementLister{enabled: enabledApplication()}, resolver, notifier)

	// Act
	err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1")

	// Assert
	if err != nil {
		t.Fatalf("OnEnvironmentDeleted: %v", err)
	}
	if resolver.gotName != "application" || notifier.gotEndpoint != "app:9000" ||
		notifier.gotEnvironmentID != "e1" || notifier.gotProjectID != "p1" || notifier.gotClusterID != "c1" {
		t.Errorf("resolver=%q notifier=%+v", resolver.gotName, notifier)
	}
}

// Database keeps state that must be settled (protection, quota, backups) before Application's
// deleter removes the CRD and Namespace, so it is told first. It also creates its own
// Environment CRD without Application, so Application's deleter is still told (IMP-08).
func TestEnvironmentDeletionHook_NotifiesDatabaseBeforeApplicationWhenDatabaseIsEnabled(t *testing.T) {
	notifier := &fakeEnvironmentDeletedNotifier{}
	hook := project.NewEnvironmentDeletionHook(
		&fakeEnablementLister{enabled: []projectrepo.ServiceEnablement{{ServiceName: "iam"}, {ServiceName: "database"}}},
		namedResolver{}, notifier)

	if err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1"); err != nil {
		t.Fatalf("OnEnvironmentDeleted: %v", err)
	}
	if got, want := notifier.endpoints, []string{"database:9000", "application:9000"}; !slices.Equal(got, want) {
		t.Errorf("notified %v, want %v", got, want)
	}
}

// Database refusing (a protected Database) must stop the deletion before the CRD is removed.
func TestEnvironmentDeletionHook_StopsAtADatabaseRefusal(t *testing.T) {
	notifier := &fakeEnvironmentDeletedNotifier{err: project.ErrEnvironmentDeletionRefused}
	hook := project.NewEnvironmentDeletionHook(
		&fakeEnablementLister{enabled: []projectrepo.ServiceEnablement{{ServiceName: "application"}, {ServiceName: "database"}}},
		namedResolver{}, notifier)

	err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1")

	if !errors.Is(err, project.ErrEnvironmentDeletionRefused) {
		t.Fatalf("err = %v, want the refusal", err)
	}
	if !slices.Equal(notifier.endpoints, []string{"database:9000"}) {
		t.Errorf("notified %v, want only database (application must not delete the CRD)", notifier.endpoints)
	}
}

// Every service that creates the Environment CRD (envs.Ensure) leaves it behind when its
// Project is told nothing: function and config create one without Application or Database
// enabled (IMP-08, CF-33).
func TestEnvironmentDeletionHook_NotifiesWhenAnyServiceThatCreatesTheEnvironmentIsEnabled(t *testing.T) {
	for _, service := range []string{"application", "database", "kv", "function", "config"} {
		t.Run(service, func(t *testing.T) {
			notifier := &fakeEnvironmentDeletedNotifier{}
			hook := project.NewEnvironmentDeletionHook(
				&fakeEnablementLister{enabled: []projectrepo.ServiceEnablement{{ServiceName: "iam"}, {ServiceName: service}}},
				namedResolver{}, notifier)

			if err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1"); err != nil {
				t.Fatalf("OnEnvironmentDeleted: %v", err)
			}
			// Application's deleter removes the CRD and Namespace for all of them; Database is
			// told first because it has its own state to settle.
			want := []string{"application:9000"}
			if service == "database" || service == "kv" {
				want = []string{service + ":9000", "application:9000"}
			}
			if !slices.Equal(notifier.endpoints, want) {
				t.Errorf("notified %v, want %v", notifier.endpoints, want)
			}
		})
	}
}

func TestEnvironmentDeletionHook_SkipsWhenApplicationNotEnabled(t *testing.T) {
	notifier := &fakeEnvironmentDeletedNotifier{}
	hook := project.NewEnvironmentDeletionHook(
		&fakeEnablementLister{enabled: []projectrepo.ServiceEnablement{{ServiceName: "iam"}}},
		&recordingResolver{endpoint: "app:9000"}, notifier)

	if err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1"); err != nil {
		t.Fatalf("OnEnvironmentDeleted: %v", err)
	}
	if notifier.calls != 0 {
		t.Errorf("notifier called %d times, want 0", notifier.calls)
	}
}

func TestEnvironmentDeletionHook_PropagatesFailures(t *testing.T) {
	boom := errors.New("boom")
	tests := map[string]*project.EnvironmentDeletionHook{
		"list enablements": project.NewEnvironmentDeletionHook(&fakeEnablementLister{err: boom}, &recordingResolver{}, &fakeEnvironmentDeletedNotifier{}),
		"resolve endpoint": project.NewEnvironmentDeletionHook(&fakeEnablementLister{enabled: enabledApplication()}, &recordingResolver{err: boom}, &fakeEnvironmentDeletedNotifier{}),
		"notify":           project.NewEnvironmentDeletionHook(&fakeEnablementLister{enabled: enabledApplication()}, &recordingResolver{endpoint: "x"}, &fakeEnvironmentDeletedNotifier{err: boom}),
	}
	for name, hook := range tests {
		t.Run(name, func(t *testing.T) {
			if err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1"); !errors.Is(err, boom) {
				t.Errorf("err = %v, want wrapping boom", err)
			}
		})
	}
}

type fakeDeletionHook struct {
	err                                error
	gotProject, gotEnvID, gotClusterID string
	order                              *[]string
}

func (f *fakeDeletionHook) OnEnvironmentDeleted(_ context.Context, projectID, environmentID, clusterID string) error {
	f.gotProject, f.gotEnvID, f.gotClusterID = projectID, environmentID, clusterID
	if f.order != nil {
		*f.order = append(*f.order, "hook")
	}
	return f.err
}

func TestEnvironmentService_DeleteEnvironment_NotifiesHookBeforeDeleting(t *testing.T) {
	var order []string
	repo := &orderedRepo{getResult: projectrepo.Environment{ID: "e1", ProjectID: "p1", ClusterID: "c1"}, order: &order}
	hook := &fakeDeletionHook{order: &order}
	svc := project.NewEnvironmentService(repo, project.WithEnvironmentDeletionHook(hook))

	if err := svc.DeleteEnvironment(context.Background(), "e1"); err != nil {
		t.Fatalf("DeleteEnvironment: %v", err)
	}
	if hook.gotProject != "p1" || hook.gotEnvID != "e1" || hook.gotClusterID != "c1" {
		t.Errorf("hook got project=%q env=%q cluster=%q", hook.gotProject, hook.gotEnvID, hook.gotClusterID)
	}
	if len(order) != 2 || order[0] != "hook" || order[1] != "delete" {
		t.Errorf("order = %v, want [hook delete]", order)
	}
}

func TestEnvironmentService_DeleteEnvironment_KeepsEnvironmentWhenHookFails(t *testing.T) {
	repo := &fakeEnvironmentRepo{getResult: projectrepo.Environment{ID: "e1", ProjectID: "p1"}}
	svc := project.NewEnvironmentService(repo, project.WithEnvironmentDeletionHook(&fakeDeletionHook{err: errors.New("down")}))

	if err := svc.DeleteEnvironment(context.Background(), "e1"); err == nil {
		t.Fatal("expected error")
	}
	if repo.gotDeleteID != "" {
		t.Errorf("repository Delete called with %q despite hook failure", repo.gotDeleteID)
	}
}

type orderedRepo struct {
	fakeEnvironmentRepo
	order *[]string
}

func (r *orderedRepo) CreateOwned(context.Context, string, string, string, map[string]string) (projectrepo.Environment, error) {
	return projectrepo.Environment{}, nil
}

func (r *orderedRepo) Delete(ctx context.Context, id string) error {
	*r.order = append(*r.order, "delete")
	return r.fakeEnvironmentRepo.Delete(ctx, id)
}

// Database and KV both settle their own state first, and Application (which removes the CRD and
// Namespace) stays last.
func TestEnvironmentDeletionHook_NotifiesDatabaseAndKVBeforeApplication(t *testing.T) {
	notifier := &fakeEnvironmentDeletedNotifier{}
	hook := project.NewEnvironmentDeletionHook(
		&fakeEnablementLister{enabled: []projectrepo.ServiceEnablement{{ServiceName: "kv"}, {ServiceName: "database"}}},
		namedResolver{}, notifier)

	if err := hook.OnEnvironmentDeleted(context.Background(), "p1", "e1", "c1"); err != nil {
		t.Fatalf("OnEnvironmentDeleted: %v", err)
	}
	if got, want := notifier.endpoints, []string{"database:9000", "kv:9000", "application:9000"}; !slices.Equal(got, want) {
		t.Errorf("notified %v, want %v", got, want)
	}
}
