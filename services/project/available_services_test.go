package project_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/svcgraph"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/project"
)

func softEdge(to string) svcgraph.Edge { return svcgraph.Edge{To: to, Kind: svcgraph.Soft} }

func TestListAvailableServices_ReturnsOnlyOptInServicesWithTheirDeclaredDescription(t *testing.T) {
	// Arrange
	registry := fakeRegistry{services: []project.RegisteredService{
		{Name: "iam", Description: "Identity and access"},
		{Name: "project", Description: "Projects"},
		{Name: "pubsub", OptIn: true, Description: "Topics and subscriptions", DependsOn: []svcgraph.Edge{hardEdge("iam")}},
		{Name: "function", OptIn: true, Description: "Run functions", DependsOn: []svcgraph.Edge{hardEdge("iam"), hardEdge("pubsub"), softEdge("build")}},
		{Name: "build", OptIn: true, Description: "Build images", DependsOn: []svcgraph.Edge{hardEdge("iam")}},
	}}
	svc := project.NewServiceEnablementService(newMemEnablementRepo(), namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(registry))

	// Act
	got, _, err := svc.ListAvailableServices(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListAvailableServices: %v", err)
	}
	want := []project.AvailableService{
		{Name: "pubsub", Description: "Topics and subscriptions"},
		{Name: "function", Description: "Run functions", Required: []string{"pubsub"}, Optional: []string{"build"}},
		{Name: "build", Description: "Build images"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestListAvailableServices_NamesTheAlwaysOnServicesApart(t *testing.T) {
	// Arrange
	registry := fakeRegistry{services: []project.RegisteredService{
		{Name: "iam"},
		{Name: "pubsub", OptIn: true},
		{Name: "manifest"},
	}}
	svc := project.NewServiceEnablementService(newMemEnablementRepo(), namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(registry))

	// Act
	_, alwaysOn, err := svc.ListAvailableServices(context.Background())

	// Assert
	if want := []string{"iam", "manifest"}; err != nil || !reflect.DeepEqual(alwaysOn, want) {
		t.Fatalf("always on = %v, %v; want %v", alwaysOn, err, want)
	}
}

func TestListAvailableServices_DropsDependenciesOnServicesThatAreNotEnableable(t *testing.T) {
	// Arrange: iam is ALWAYS_ON and an unregistered name has no registry row.
	registry := fakeRegistry{services: []project.RegisteredService{
		{Name: "iam"},
		{Name: "routing", OptIn: true, DependsOn: []svcgraph.Edge{hardEdge("iam"), softEdge("ghost")}},
	}}
	svc := project.NewServiceEnablementService(newMemEnablementRepo(), namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(registry))

	// Act
	got, _, err := svc.ListAvailableServices(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListAvailableServices: %v", err)
	}
	if len(got) != 1 || len(got[0].Required) != 0 || len(got[0].Optional) != 0 {
		t.Fatalf("got %+v, want routing without dependencies", got)
	}
}

func TestListAvailableServices_FailsWhenNoRegistryIsConfigured(t *testing.T) {
	// Arrange
	svc := project.NewServiceEnablementService(newMemEnablementRepo(), namedEndpointResolver{}, &orderNotifier{})

	// Act
	_, _, err := svc.ListAvailableServices(context.Background())

	// Assert
	if err == nil {
		t.Fatal("ListAvailableServices succeeded without a service registry")
	}
}

func TestListAvailableServices_WrapsARegistryError(t *testing.T) {
	// Arrange
	boom := errors.New("iam unavailable")
	svc := project.NewServiceEnablementService(newMemEnablementRepo(), namedEndpointResolver{}, &orderNotifier{}, project.WithServiceRegistry(failingRegistry{err: boom}))

	// Act
	_, _, err := svc.ListAvailableServices(context.Background())

	// Assert
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
}

type failingRegistry struct{ err error }

func (f failingRegistry) ListRegisteredServices(context.Context) ([]project.RegisteredService, error) {
	return nil, f.err
}

func TestIAMServiceRegistry_CarriesTheDeclaredDescription(t *testing.T) {
	// Arrange
	registry := project.NewIAMServiceRegistry(fakeIAMRegistryClient{resp: &iamv1.ListRegisteredServicesResponse{Services: []*iamv1.RegisteredService{
		{ServiceName: "pubsub", Lifecycle: &serviceoperatorv1.ServiceLifecycleSpec{
			Enablement:  serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN,
			Description: "Topics and subscriptions",
		}},
	}}})

	// Act
	got, err := registry.ListRegisteredServices(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListRegisteredServices: %v", err)
	}
	if len(got) != 1 || got[0].Description != "Topics and subscriptions" {
		t.Fatalf("got %+v, want description carried from the lifecycle", got)
	}
}

func TestServer_ListAvailableServices_ReturnsTheDeclaredServices(t *testing.T) {
	// Arrange
	server := newServerWithEnablements(&fakeServiceEnablementService{availableResult: []project.AvailableService{
		{Name: "function", Description: "Run functions", Required: []string{"pubsub"}, Optional: []string{"build"}},
	}, availableAlwaysOn: []string{"manifest"}})
	req := withCallerHeaders(&projectv1.ListAvailableServicesRequest{ProjectId: "proj-1"})

	// Act
	resp, err := server.ListAvailableServices(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListAvailableServices: %v", err)
	}
	got := resp.GetServices()
	if len(got) != 1 || got[0].GetServiceName() != "function" || got[0].GetDescription() != "Run functions" ||
		!reflect.DeepEqual(got[0].GetRequiredServices(), []string{"pubsub"}) || !reflect.DeepEqual(got[0].GetOptionalServices(), []string{"build"}) {
		t.Fatalf("services = %v", got)
	}
	if !reflect.DeepEqual(resp.GetAlwaysOnServices(), []string{"manifest"}) {
		t.Fatalf("always on = %v", resp.GetAlwaysOnServices())
	}
}

func TestServer_ListAvailableServices_RejectsACallerWithoutServiceReadPermission(t *testing.T) {
	// Arrange
	server := project.NewServer(&fakeProjectService{}, &fakeEnvironmentService{}, &fakeServiceEnablementService{}, newDenyAllPermissionChecker())
	req := withCallerHeaders(&projectv1.ListAvailableServicesRequest{ProjectId: "proj-1"})

	// Act
	_, err := server.ListAvailableServices(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeNotFound && connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want a permission rejection", connect.CodeOf(err), err)
	}
}

func TestServer_ListAvailableServices_MapsARegistryFailureToAnError(t *testing.T) {
	// Arrange
	server := newServerWithEnablements(&fakeServiceEnablementService{availableErr: errors.New("iam unavailable")})
	req := withCallerHeaders(&projectv1.ListAvailableServicesRequest{ProjectId: "proj-1"})

	// Act
	_, err := server.ListAvailableServices(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err == nil {
		t.Fatalf("err = %v, want an error", err)
	}
}

func TestServer_EnableService_MapsAnAlreadyEnabledServiceToAlreadyExists(t *testing.T) {
	// Arrange
	repoErr := fmt.Errorf("projectrepo: create service enablement %q: %w", "pubsub", projectrepo.ErrAlreadyEnabled)
	server := newServerWithEnablements(&fakeServiceEnablementService{enableErr: repoErr})

	// Act
	_, err := server.EnableService(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.EnableServiceRequest{ProjectId: "proj-1", ServiceName: "pubsub"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("err = %v, want CodeAlreadyExists", err)
	}
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		t.Fatalf("err = %v, want a *connect.Error", err)
	}
	if want := `service "pubsub" is already enabled`; connectErr.Message() != want {
		t.Errorf("message = %q, want %q", connectErr.Message(), want)
	}
}
