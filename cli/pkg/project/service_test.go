package project_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeServiceServer struct {
	projectv1.UnimplementedProjectServiceServer

	enabled      *projectv1.EnableServiceRequest
	disabled     *projectv1.DisableServiceRequest
	listProject  string
	enableErr    error
	enabledNames []string
	// enablingPolls is how many list calls report ENABLING before ACTIVE.
	enablingPolls int
	listCalls     int
}

func (f *fakeServiceServer) EnableService(ctx context.Context, req *projectv1.EnableServiceRequest) (*projectv1.EnableServiceResponse, error) {
	if f.enableErr != nil {
		return nil, f.enableErr
	}
	f.enabled = req
	return &projectv1.EnableServiceResponse{EnabledService: &projectv1.EnabledService{ProjectId: req.ProjectId, ServiceName: req.ServiceName}}, nil
}

func (f *fakeServiceServer) DisableService(ctx context.Context, req *projectv1.DisableServiceRequest) (*projectv1.DisableServiceResponse, error) {
	f.disabled = req
	return &projectv1.DisableServiceResponse{}, nil
}

func (f *fakeServiceServer) ListEnabledServices(ctx context.Context, req *projectv1.ListEnabledServicesRequest) (*projectv1.ListEnabledServicesResponse, error) {
	f.listProject = req.ProjectId
	resp := &projectv1.ListEnabledServicesResponse{}
	f.listCalls++
	phase := commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
	if f.listCalls <= f.enablingPolls {
		phase = commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
	}
	for _, n := range f.enabledNames {
		resp.EnabledServices = append(resp.EnabledServices, &projectv1.EnabledService{ProjectId: req.ProjectId, ServiceName: n, Status: &commonv1.ResourceStatus{Phase: phase}})
	}
	return resp, nil
}

func TestServicesEnable_EnablesService(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "enable", "application", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.enabled == nil || fake.enabled.ProjectId != "proj-1" || fake.enabled.ServiceName != "application" {
		t.Errorf("EnableService got %+v, want ProjectId=proj-1 ServiceName=application", fake.enabled)
	}
	if !strings.Contains(stdout.String(), "application") {
		t.Errorf("output = %q, want the service name", stdout.String())
	}
}

func TestServicesEnable_ReportsPermissionDenied(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{enableErr: status.Error(codes.PermissionDenied, "lacks project.services.enable")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "enable", "application", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("want an error when the server denies the request")
	}
}

func TestServicesDisable_DisablesWithoutPromptWhenYes(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "disable", "build", "--project", "proj-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.disabled == nil || fake.disabled.ProjectId != "proj-1" || fake.disabled.ServiceName != "build" {
		t.Errorf("DisableService got %+v, want ProjectId=proj-1 ServiceName=build", fake.disabled)
	}
}

func TestServicesList_RendersEnabledServices(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{enabledNames: []string{"application", "build"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "list", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.listProject != "proj-1" {
		t.Errorf("ListEnabledServices saw project_id = %q, want proj-1", fake.listProject)
	}
	for _, want := range []string{"application", "build"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want it to contain %q", stdout.String(), want)
		}
	}
}

func TestServicesEnable_ReturnsAtOnceAndSaysHowToCheckTheState(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "enable", "application", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.listProject != "" {
		t.Error("enable watched the state without --wait")
	}
	if !strings.Contains(stdout.String(), "services list") {
		t.Errorf("output = %q, want the command that shows the state", stdout.String())
	}
}

func TestServicesEnable_WaitPollsUntilTheServiceIsActive(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{enabledNames: []string{"application"}, enablingPolls: 1}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "enable", "application", "--project", "proj-1", "--wait")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.listCalls < 2 {
		t.Errorf("list calls = %d, want it to poll past ENABLING", fake.listCalls)
	}
	if !strings.Contains(stdout.String(), "active") {
		t.Errorf("output = %q, want it to say the service is active", stdout.String())
	}
}

func TestServicesEnable_WaitTimesOutWhileStillEnabling(t *testing.T) {
	// Arrange
	fake := &fakeServiceServer{enabledNames: []string{"application"}, enablingPolls: 1000}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "enable", "application", "--project", "proj-1", "--wait", "--wait-timeout", "50ms")

	// Assert
	if err == nil {
		t.Fatal("want the timeout reported")
	}
}
