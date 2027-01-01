package application_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

type mockApplicationServer struct {
	applicationv1.UnimplementedApplicationServiceServer
	createApplication   func(context.Context, *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error)
	getApplication      func(context.Context, *applicationv1.GetApplicationRequest) (*applicationv1.Application, error)
	listApplications    func(context.Context, *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error)
	updateApplication   func(context.Context, *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error)
	suspendApplication  func(context.Context, *applicationv1.SuspendApplicationRequest) (*applicationv1.Application, error)
	resumeApplication   func(context.Context, *applicationv1.ResumeApplicationRequest) (*applicationv1.Application, error)
	rotateWebhookSecret func(context.Context, *applicationv1.RotateWebhookSecretRequest) (*applicationv1.RotateWebhookSecretResponse, error)
	setAutoActivate     func(context.Context, *applicationv1.SetAutoActivateRequest) (*applicationv1.SetAutoActivateResponse, error)
	getAutoActivate     func(context.Context, *applicationv1.GetAutoActivateRequest) (*applicationv1.GetAutoActivateResponse, error)
	deleteApplication   func(context.Context, *applicationv1.DeleteApplicationRequest) (*applicationv1.DeleteApplicationResponse, error)
}

func (m *mockApplicationServer) CreateApplication(ctx context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
	return m.createApplication(ctx, req)
}

func (m *mockApplicationServer) GetApplication(ctx context.Context, req *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	return m.getApplication(ctx, req)
}

func (m *mockApplicationServer) ListApplications(ctx context.Context, req *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
	return m.listApplications(ctx, req)
}

func (m *mockApplicationServer) UpdateApplication(ctx context.Context, req *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error) {
	return m.updateApplication(ctx, req)
}

func (m *mockApplicationServer) SuspendApplication(ctx context.Context, req *applicationv1.SuspendApplicationRequest) (*applicationv1.Application, error) {
	return m.suspendApplication(ctx, req)
}

func (m *mockApplicationServer) ResumeApplication(ctx context.Context, req *applicationv1.ResumeApplicationRequest) (*applicationv1.Application, error) {
	return m.resumeApplication(ctx, req)
}

func (m *mockApplicationServer) RotateWebhookSecret(ctx context.Context, req *applicationv1.RotateWebhookSecretRequest) (*applicationv1.RotateWebhookSecretResponse, error) {
	return m.rotateWebhookSecret(ctx, req)
}

func (m *mockApplicationServer) SetAutoActivate(ctx context.Context, req *applicationv1.SetAutoActivateRequest) (*applicationv1.SetAutoActivateResponse, error) {
	return m.setAutoActivate(ctx, req)
}

func (m *mockApplicationServer) GetAutoActivate(ctx context.Context, req *applicationv1.GetAutoActivateRequest) (*applicationv1.GetAutoActivateResponse, error) {
	return m.getAutoActivate(ctx, req)
}

func (m *mockApplicationServer) DeleteApplication(ctx context.Context, req *applicationv1.DeleteApplicationRequest) (*applicationv1.DeleteApplicationResponse, error) {
	return m.deleteApplication(ctx, req)
}

func TestCreateApplication_SendsRequestAndReturnsApplication(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.CreateApplicationRequest
	mock := &mockApplicationServer{
		createApplication: func(_ context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
			gotReq = req
			return &applicationv1.Application{ApplicationId: "app-1", DisplayName: req.DisplayName}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	app, err := client.CreateApplication(context.Background(), &applicationv1.CreateApplicationRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", DisplayName: "web",
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateApplication: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.DisplayName != "web" {
		t.Errorf("request = %+v", gotReq)
	}
	if app.ApplicationId != "app-1" {
		t.Errorf("ApplicationId = %q, want app-1", app.ApplicationId)
	}
}

func TestGetApplication_SendsIDs(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.GetApplicationRequest
	mock := &mockApplicationServer{
		getApplication: func(_ context.Context, req *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
			gotReq = req
			return &applicationv1.Application{ApplicationId: req.ApplicationId}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	app, err := client.GetApplication(context.Background(), "p-1", "env-1", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("GetApplication: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.ApplicationId != "app-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if app.ApplicationId != "app-1" {
		t.Errorf("ApplicationId = %q", app.ApplicationId)
	}
}

func TestListApplications_FollowsPagination(t *testing.T) {
	// Arrange
	mock := &mockApplicationServer{
		listApplications: func(_ context.Context, req *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
			if req.ProjectId != "p-1" || req.EnvironmentId != "env-1" {
				t.Errorf("request = %+v", req)
			}
			if req.PageToken == "" {
				return &applicationv1.ListApplicationsResponse{
					Applications:  []*applicationv1.Application{{ApplicationId: "a"}},
					NextPageToken: "next",
				}, nil
			}
			return &applicationv1.ListApplicationsResponse{Applications: []*applicationv1.Application{{ApplicationId: "b"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var got []string
	for app, err := range client.ListApplications(context.Background(), "p-1", "env-1") {
		if err != nil {
			t.Fatalf("ListApplications: %v", err)
		}
		got = append(got, app.ApplicationId)
	}

	// Assert
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("got %v, want [a b]", got)
	}
}

func TestUpdateApplication_SendsRequest(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.UpdateApplicationRequest
	mock := &mockApplicationServer{
		updateApplication: func(_ context.Context, req *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error) {
			gotReq = req
			return &applicationv1.Application{ApplicationId: req.ApplicationId, DisplayName: req.GetResource().GetDisplayName()}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	app, err := client.UpdateApplication(context.Background(), &applicationv1.UpdateApplicationRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", ApplicationId: "app-1",
		Resource: &applicationv1.Application{DisplayName: "renamed"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})

	// Assert
	if err != nil {
		t.Fatalf("UpdateApplication: %v", err)
	}
	if gotReq.GetResource().GetDisplayName() != "renamed" || gotReq.GetUpdateMask().GetPaths()[0] != "display_name" || app.DisplayName != "renamed" {
		t.Errorf("req=%+v app=%+v", gotReq, app)
	}
}

func TestSuspendApplication_SendsIDsAndReturnsSuspended(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.SuspendApplicationRequest
	mock := &mockApplicationServer{
		suspendApplication: func(_ context.Context, req *applicationv1.SuspendApplicationRequest) (*applicationv1.Application, error) {
			gotReq = req
			return &applicationv1.Application{ApplicationId: req.ApplicationId, Suspended: true}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	app, err := client.SuspendApplication(context.Background(), "p-1", "env-1", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("SuspendApplication: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.ApplicationId != "app-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if !app.Suspended {
		t.Error("Suspended = false, want true")
	}
}

func TestResumeApplication_SendsIDsAndReturnsResumed(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.ResumeApplicationRequest
	mock := &mockApplicationServer{
		resumeApplication: func(_ context.Context, req *applicationv1.ResumeApplicationRequest) (*applicationv1.Application, error) {
			gotReq = req
			return &applicationv1.Application{ApplicationId: req.ApplicationId}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	app, err := client.ResumeApplication(context.Background(), "p-1", "env-1", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("ResumeApplication: %v", err)
	}
	if gotReq.ApplicationId != "app-1" || app.Suspended {
		t.Errorf("req=%+v app=%+v", gotReq, app)
	}
}

func TestDeleteApplication_SendsIDs(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.DeleteApplicationRequest
	mock := &mockApplicationServer{
		deleteApplication: func(_ context.Context, req *applicationv1.DeleteApplicationRequest) (*applicationv1.DeleteApplicationResponse, error) {
			gotReq = req
			return &applicationv1.DeleteApplicationResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DeleteApplication(context.Background(), "p-1", "env-1", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteApplication: %v", err)
	}
	if gotReq.ApplicationId != "app-1" {
		t.Errorf("request = %+v", gotReq)
	}
}

func TestSuspendApplication_ReturnsError(t *testing.T) {
	// Arrange
	mock := &mockApplicationServer{
		suspendApplication: func(context.Context, *applicationv1.SuspendApplicationRequest) (*applicationv1.Application, error) {
			return nil, status.Error(codes.NotFound, "no such application")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.SuspendApplication(context.Background(), "p-1", "env-1", "missing")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("code = %v, want NotFound", status.Code(err))
	}
}

var _ = application.NewClient

func TestCreateApplication_RetriesOnUnavailableUntilNamespaceReady(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockApplicationServer{
		createApplication: func(_ context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
			calls++
			if calls < 3 {
				return nil, status.Error(codes.Unavailable, "namespace not ready")
			}
			return &applicationv1.Application{ApplicationId: "app-1", DisplayName: req.DisplayName}, nil
		},
	}
	client := newTestClient(t, mock, application.WithCreateRetry(5, time.Millisecond))

	// Act
	got, err := client.CreateApplication(context.Background(), &applicationv1.CreateApplicationRequest{DisplayName: "web"})

	// Assert
	if err != nil {
		t.Fatalf("CreateApplication: %v", err)
	}
	if got.GetApplicationId() != "app-1" || calls != 3 {
		t.Fatalf("got id=%q calls=%d, want app-1 after 3 calls", got.GetApplicationId(), calls)
	}
}

func TestCreateApplication_GivesUpAfterMaxAttempts(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockApplicationServer{
		createApplication: func(context.Context, *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
			calls++
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		},
	}
	client := newTestClient(t, mock, application.WithCreateRetry(3, time.Millisecond))

	// Act
	_, err := client.CreateApplication(context.Background(), &applicationv1.CreateApplicationRequest{})

	// Assert
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("code = %v, want Unavailable", status.Code(err))
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
}

func TestCreateApplication_DoesNotRetryNonRetryableErrors(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockApplicationServer{
		createApplication: func(context.Context, *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
			calls++
			return nil, status.Error(codes.AlreadyExists, "slug taken")
		},
	}
	client := newTestClient(t, mock, application.WithCreateRetry(5, time.Millisecond))

	// Act
	_, err := client.CreateApplication(context.Background(), &applicationv1.CreateApplicationRequest{})

	// Assert
	if status.Code(err) != codes.AlreadyExists || calls != 1 {
		t.Fatalf("code=%v calls=%d, want AlreadyExists after 1 call", status.Code(err), calls)
	}
}

func TestCreateApplication_StopsRetryingWhenContextCancelled(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	mock := &mockApplicationServer{
		createApplication: func(context.Context, *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
			cancel()
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		},
	}
	client := newTestClient(t, mock, application.WithCreateRetry(5, time.Hour))

	// Act
	_, err := client.CreateApplication(ctx, &applicationv1.CreateApplicationRequest{})

	// Assert
	if err == nil {
		t.Fatal("want an error once the context is cancelled")
	}
}

func TestRotateWebhookSecret_SendsIDsAndReturnsTheSecretAndPath(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.RotateWebhookSecretRequest
	mock := &mockApplicationServer{
		rotateWebhookSecret: func(_ context.Context, req *applicationv1.RotateWebhookSecretRequest) (*applicationv1.RotateWebhookSecretResponse, error) {
			gotReq = req
			return &applicationv1.RotateWebhookSecretResponse{Secret: "s3cret", WebhookPath: "/webhooks/git/app-1"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	resp, err := client.RotateWebhookSecret(context.Background(), "p-1", "env-1", "app-1")

	// Assert
	if err != nil {
		t.Fatalf("RotateWebhookSecret: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.ApplicationId != "app-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if resp.Secret != "s3cret" || resp.WebhookPath != "/webhooks/git/app-1" {
		t.Errorf("response = %+v", resp)
	}
}

func TestSetAutoActivate_SendsScopeAndFlagAndReturnsTheStoredValue(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.SetAutoActivateRequest
	mock := &mockApplicationServer{
		setAutoActivate: func(_ context.Context, req *applicationv1.SetAutoActivateRequest) (*applicationv1.SetAutoActivateResponse, error) {
			gotReq = req
			return &applicationv1.SetAutoActivateResponse{AutoActivate: req.AutoActivate}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	enabled, err := client.SetAutoActivate(context.Background(), "p-1", "env-1", true)

	// Assert
	if err != nil {
		t.Fatalf("SetAutoActivate: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || !gotReq.AutoActivate {
		t.Errorf("request = %+v", gotReq)
	}
	if !enabled {
		t.Error("enabled = false, want the stored value true")
	}
}

func TestGetAutoActivate_SendsScopeAndReturnsTheStoredValue(t *testing.T) {
	// Arrange
	var gotReq *applicationv1.GetAutoActivateRequest
	mock := &mockApplicationServer{
		getAutoActivate: func(_ context.Context, req *applicationv1.GetAutoActivateRequest) (*applicationv1.GetAutoActivateResponse, error) {
			gotReq = req
			return &applicationv1.GetAutoActivateResponse{AutoActivate: true}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	enabled, err := client.GetAutoActivate(context.Background(), "p-1", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("GetAutoActivate: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if !enabled {
		t.Error("enabled = false, want the stored value true")
	}
}
