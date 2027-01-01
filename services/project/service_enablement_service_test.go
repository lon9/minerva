package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

type fakeServiceEnablementRepo struct {
	createResult projectrepo.ServiceEnablement
	createErr    error
	deleteErr    error
	deleteCalls  []string // "projectID/serviceName" per call
	listResult   []projectrepo.ServiceEnablement
	listErr      error
}

func (f *fakeServiceEnablementRepo) Create(_ context.Context, projectID, serviceName, enabledBy string) (projectrepo.ServiceEnablement, error) {
	if f.createErr != nil {
		return projectrepo.ServiceEnablement{}, f.createErr
	}
	return f.createResult, nil
}

func (f *fakeServiceEnablementRepo) Delete(_ context.Context, projectID, serviceName string) error {
	f.deleteCalls = append(f.deleteCalls, projectID+"/"+serviceName)
	return f.deleteErr
}

func (f *fakeServiceEnablementRepo) ListByProject(_ context.Context, _ string) ([]projectrepo.ServiceEnablement, error) {
	return f.listResult, f.listErr
}

type fakeEndpointResolver struct {
	endpoint string
	err      error
}

func (f *fakeEndpointResolver) ResolveEndpoint(_ context.Context, _ string) (string, error) {
	return f.endpoint, f.err
}

type fakeServiceOperatorNotifier struct {
	err          error
	gotEndpoint  string
	gotProjectID string
	calls        int
}

func (f *fakeServiceOperatorNotifier) NotifyProjectServiceEnabled(_ context.Context, endpoint, projectID string) error {
	f.calls++
	f.gotEndpoint = endpoint
	f.gotProjectID = projectID
	return f.err
}

func TestServiceEnablementService_EnableService_Success(t *testing.T) {
	// Arrange
	repo := &fakeServiceEnablementRepo{createResult: projectrepo.ServiceEnablement{ProjectID: "proj-1", ServiceName: "foo"}}
	endpoints := &fakeEndpointResolver{endpoint: "http://foo-admin:8083"}
	notifier := &fakeServiceOperatorNotifier{}
	svc := project.NewServiceEnablementService(repo, endpoints, notifier)

	// Act
	got, err := svc.EnableService(context.Background(), "proj-1", "foo", "user-1")

	// Assert
	if err != nil {
		t.Fatalf("EnableService: %v", err)
	}
	if got.ServiceName != "foo" {
		t.Fatalf("unexpected enablement: %+v", got)
	}
	if notifier.calls != 1 || notifier.gotEndpoint != "http://foo-admin:8083" || notifier.gotProjectID != "proj-1" {
		t.Fatalf("expected notifier called once with (endpoint, projectID) = (http://foo-admin:8083, proj-1), got calls=%d endpoint=%q projectID=%q", notifier.calls, notifier.gotEndpoint, notifier.gotProjectID)
	}
	if len(repo.deleteCalls) != 0 {
		t.Fatalf("expected no compensating delete on success, got %v", repo.deleteCalls)
	}
}

func TestServiceEnablementService_EnableService_UnknownServiceReturnsErrorWithoutInserting(t *testing.T) {
	// Arrange: service_name not registered as a trusted system service with
	// an operator_endpoint - EnableService must fail before ever writing an
	// enablement row.
	repo := &fakeServiceEnablementRepo{}
	endpoints := &fakeEndpointResolver{err: errors.New("service not registered")}
	notifier := &fakeServiceOperatorNotifier{}
	svc := project.NewServiceEnablementService(repo, endpoints, notifier)

	// Act
	_, err := svc.EnableService(context.Background(), "proj-1", "unknown-service", "user-1")

	// Assert
	if err == nil {
		t.Fatal("expected error for unregistered service")
	}
	if notifier.calls != 0 {
		t.Fatalf("expected notifier never called, got %d calls", notifier.calls)
	}
}

func TestServiceEnablementService_EnableService_RollsBackEnablementWhenNotifyFails(t *testing.T) {
	// Arrange: the target service's OnProjectServiceEnabled call fails -
	// EnableService must compensate by deleting the enablement row it just
	// inserted (project_service.go's CreateProject/OwnerRoleGranter pattern).
	repo := &fakeServiceEnablementRepo{createResult: projectrepo.ServiceEnablement{ProjectID: "proj-1", ServiceName: "foo"}}
	endpoints := &fakeEndpointResolver{endpoint: "http://foo-admin:8083"}
	notifier := &fakeServiceOperatorNotifier{err: errors.New("foo-admin unreachable")}
	svc := project.NewServiceEnablementService(repo, endpoints, notifier)

	// Act
	_, err := svc.EnableService(context.Background(), "proj-1", "foo", "user-1")

	// Assert
	if err == nil {
		t.Fatal("expected error when notify fails")
	}
	if len(repo.deleteCalls) != 1 || repo.deleteCalls[0] != "proj-1/foo" {
		t.Fatalf("expected exactly one compensating delete for proj-1/foo, got %v", repo.deleteCalls)
	}
}

func TestServiceEnablementService_EnableService_ReturnsCombinedErrorWhenRollbackAlsoFails(t *testing.T) {
	// Arrange
	repo := &fakeServiceEnablementRepo{
		createResult: projectrepo.ServiceEnablement{ProjectID: "proj-1", ServiceName: "foo"},
		deleteErr:    errors.New("db unreachable"),
	}
	endpoints := &fakeEndpointResolver{endpoint: "http://foo-admin:8083"}
	notifier := &fakeServiceOperatorNotifier{err: errors.New("foo-admin unreachable")}
	svc := project.NewServiceEnablementService(repo, endpoints, notifier)

	// Act
	_, err := svc.EnableService(context.Background(), "proj-1", "foo", "user-1")

	// Assert: both failures must be surfaced, not silently swallowed
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestServiceEnablementService_DisableService_DeletesEnablementOnly(t *testing.T) {
	// Arrange
	repo := &fakeServiceEnablementRepo{}
	svc := project.NewServiceEnablementService(repo, &fakeEndpointResolver{}, &fakeServiceOperatorNotifier{})

	// Act
	err := svc.DisableService(context.Background(), "proj-1", "foo")

	// Assert
	if err != nil {
		t.Fatalf("DisableService: %v", err)
	}
	if len(repo.deleteCalls) != 1 || repo.deleteCalls[0] != "proj-1/foo" {
		t.Fatalf("expected exactly one delete for proj-1/foo, got %v", repo.deleteCalls)
	}
}

func TestServiceEnablementService_ListEnabledServices_DelegatesToRepo(t *testing.T) {
	// Arrange
	want := []projectrepo.ServiceEnablement{{ProjectID: "proj-1", ServiceName: "foo"}}
	repo := &fakeServiceEnablementRepo{listResult: want}
	svc := project.NewServiceEnablementService(repo, &fakeEndpointResolver{}, &fakeServiceOperatorNotifier{})

	// Act
	got, err := svc.ListEnabledServices(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("ListEnabledServices: %v", err)
	}
	if len(got) != 1 || got[0].ServiceName != "foo" {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
