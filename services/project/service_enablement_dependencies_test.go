package project_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/svcgraph"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

// memEnablementRepo is an in-memory enablement store recording creation order.
type memEnablementRepo struct {
	enabled map[string]bool
	ever    map[string]bool
	created []string
	deleted []string
	failOn  string // Create fails for this service name
}

func newMemEnablementRepo(enabled ...string) *memEnablementRepo {
	r := &memEnablementRepo{enabled: map[string]bool{}, ever: map[string]bool{}}
	for _, e := range enabled {
		r.enabled[e] = true
		r.ever[e] = true
	}
	return r
}

func (r *memEnablementRepo) Create(_ context.Context, projectID, serviceName, enabledBy string) (projectrepo.ServiceEnablement, error) {
	if serviceName == r.failOn {
		return projectrepo.ServiceEnablement{}, errors.New("boom")
	}
	r.enabled[serviceName] = true
	r.ever[serviceName] = true
	r.created = append(r.created, serviceName)
	return projectrepo.ServiceEnablement{ProjectID: projectID, ServiceName: serviceName, EnabledBy: enabledBy}, nil
}

func (r *memEnablementRepo) Delete(_ context.Context, _, serviceName string) error {
	delete(r.enabled, serviceName)
	r.deleted = append(r.deleted, serviceName)
	return nil
}

func (r *memEnablementRepo) ListByProject(context.Context, string) ([]projectrepo.ServiceEnablement, error) {
	var out []projectrepo.ServiceEnablement
	for name := range r.enabled {
		out = append(out, projectrepo.ServiceEnablement{ServiceName: name})
	}
	return out, nil
}

func (r *memEnablementRepo) ListEverEnabled(context.Context, string) ([]string, error) {
	return slices.Sorted(maps.Keys(r.ever)), nil
}

type namedEndpointResolver struct{}

func (namedEndpointResolver) ResolveEndpoint(_ context.Context, name string) (string, error) {
	return "ep-" + name, nil
}

type orderNotifier struct {
	endpoints []string
	failOn    string
}

func (n *orderNotifier) NotifyProjectServiceEnabled(_ context.Context, endpoint, _ string) error {
	n.endpoints = append(n.endpoints, endpoint)
	if endpoint == n.failOn {
		return errors.New("notify failed")
	}
	return nil
}

type fakeRegistry struct{ services []project.RegisteredService }

func (f fakeRegistry) ListRegisteredServices(context.Context) ([]project.RegisteredService, error) {
	return f.services, nil
}

func hardEdge(to string) svcgraph.Edge { return svcgraph.Edge{To: to, Kind: svcgraph.Hard} }

// adr0076Registry is ADR-0076's classification: iam is ALWAYS_ON, the workload services OPT_IN.
func adr0076Registry() fakeRegistry {
	return fakeRegistry{services: []project.RegisteredService{
		{Name: "iam"},
		{Name: "application", OptIn: true, DependsOn: []svcgraph.Edge{hardEdge("iam")}},
		{Name: "registry", OptIn: true, DependsOn: []svcgraph.Edge{hardEdge("iam")}},
		{Name: "build", OptIn: true, DependsOn: []svcgraph.Edge{hardEdge("iam"), hardEdge("application"), hardEdge("registry")}},
		{Name: "release", OptIn: true, DependsOn: []svcgraph.Edge{hardEdge("iam"), hardEdge("application"), hardEdge("build")}},
	}}
}

func TestEnableService_EnablesMissingHardDependenciesFirstInDependencyOrder(t *testing.T) {
	// Arrange
	repo := newMemEnablementRepo()
	notifier := &orderNotifier{}
	svc := project.NewServiceEnablementService(repo, namedEndpointResolver{}, notifier, project.WithServiceRegistry(adr0076Registry()))

	// Act
	got, err := svc.EnableService(context.Background(), "proj-1", "release", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("EnableService: %v", err)
	}
	wantOrder := []string{"application", "registry", "build", "release"}
	if !reflect.DeepEqual(repo.created, wantOrder) {
		t.Fatalf("enablement order = %v, want %v", repo.created, wantOrder)
	}
	wantNotified := []string{"ep-application", "ep-registry", "ep-build", "ep-release"}
	if !reflect.DeepEqual(notifier.endpoints, wantNotified) {
		t.Fatalf("notified = %v, want %v", notifier.endpoints, wantNotified)
	}
	if got.ServiceName != "release" {
		t.Fatalf("returned enablement for %q, want the requested service release", got.ServiceName)
	}
}

func TestEnableService_SkipsDependenciesAlreadyEnabled(t *testing.T) {
	repo := newMemEnablementRepo("application")
	svc := project.NewServiceEnablementService(repo, namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(adr0076Registry()))

	if _, err := svc.EnableService(context.Background(), "proj-1", "build", "user-1"); err != nil {
		t.Fatalf("EnableService: %v", err)
	}

	if want := []string{"registry", "build"}; !reflect.DeepEqual(repo.created, want) {
		t.Fatalf("created = %v, want %v", repo.created, want)
	}
}

func TestEnableService_RollsBackEverythingItEnabledWhenALaterStepFails(t *testing.T) {
	// Arrange: build's notification fails after application and registry were enabled.
	repo := newMemEnablementRepo()
	notifier := &orderNotifier{failOn: "ep-build"}
	svc := project.NewServiceEnablementService(repo, namedEndpointResolver{}, notifier, project.WithServiceRegistry(adr0076Registry()))

	// Act
	_, err := svc.EnableService(context.Background(), "proj-1", "build", "user-1")

	// Assert
	if err == nil {
		t.Fatal("EnableService succeeded, want an error")
	}
	if len(repo.enabled) != 0 {
		t.Fatalf("still enabled after rollback: %v (deleted %v)", repo.enabled, repo.deleted)
	}
}

func TestEnableService_FailsWithFailedPreconditionNamingAnUnregisteredDependency(t *testing.T) {
	// Arrange: build depends on registry, which is not registered.
	reg := fakeRegistry{services: []project.RegisteredService{
		{Name: "build", OptIn: true, DependsOn: []svcgraph.Edge{hardEdge("registry")}},
	}}
	repo := newMemEnablementRepo()
	svc := project.NewServiceEnablementService(repo, namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(reg))

	// Act
	_, err := svc.EnableService(context.Background(), "proj-1", "build", "user-1")

	// Assert
	var missing *svcgraph.UnregisteredDependencyError
	if !errors.As(err, &missing) || missing.Service != "registry" {
		t.Fatalf("err = %v, want UnregisteredDependencyError{registry}", err)
	}
	if len(repo.created) != 0 {
		t.Fatalf("enabled %v despite the missing dependency", repo.created)
	}
}

func TestDisableService_RefusesWhileAnEnabledServiceHardDependsOnIt(t *testing.T) {
	// Arrange
	repo := newMemEnablementRepo("application", "build")
	svc := project.NewServiceEnablementService(repo, namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(adr0076Registry()))

	// Act
	err := svc.DisableService(context.Background(), "proj-1", "application")

	// Assert
	var blocked *project.DependentServicesError
	if !errors.As(err, &blocked) || !reflect.DeepEqual(blocked.Dependents, []string{"build"}) {
		t.Fatalf("err = %v, want DependentServicesError{[build]}", err)
	}
	if !repo.enabled["application"] {
		t.Fatal("application was disabled despite the dependent")
	}
}

func TestDisableService_SucceedsWhenNoEnabledServiceDependsOnIt(t *testing.T) {
	repo := newMemEnablementRepo("application")
	svc := project.NewServiceEnablementService(repo, namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(adr0076Registry()))

	if err := svc.DisableService(context.Background(), "proj-1", "application"); err != nil {
		t.Fatalf("DisableService: %v", err)
	}
	if repo.enabled["application"] {
		t.Fatal("application still enabled")
	}
}

func newServerWithEnablements(enablements *fakeServiceEnablementService) *project.Server {
	return project.NewServer(&fakeProjectService{}, &fakeEnvironmentService{}, enablements, newAllowAllPermissionChecker())
}

func TestServer_DisableService_MapsDependentServicesToFailedPrecondition(t *testing.T) {
	// Arrange
	server := newServerWithEnablements(&fakeServiceEnablementService{disableErr: &project.DependentServicesError{Service: "application", Dependents: []string{"build"}}})
	req := withCallerHeaders(&projectv1.DisableServiceRequest{ProjectId: "proj-1", ServiceName: "application"})

	// Act
	_, err := server.DisableService(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
	}
}

func TestServer_EnableService_MapsAnUnregisteredDependencyToFailedPrecondition(t *testing.T) {
	// Arrange
	server := newServerWithEnablements(&fakeServiceEnablementService{enableErr: fmt.Errorf("enable: %w", &svcgraph.UnregisteredDependencyError{Service: "registry"})})
	req := withCallerHeaders(&projectv1.EnableServiceRequest{ProjectId: "proj-1", ServiceName: "build"})

	// Act
	_, err := server.EnableService(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "registry") {
		t.Fatalf("error %q does not name the service to enable first (registry)", err)
	}
}
