package project_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockUpdateServer struct {
	projectv1.UnimplementedProjectServiceServer
	updateProject     func(context.Context, *projectv1.UpdateProjectRequest) (*projectv1.Project, error)
	updateEnvironment func(context.Context, *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error)
}

func (m *mockUpdateServer) UpdateProject(ctx context.Context, req *projectv1.UpdateProjectRequest) (*projectv1.Project, error) {
	return m.updateProject(ctx, req)
}

func (m *mockUpdateServer) UpdateEnvironment(ctx context.Context, req *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error) {
	return m.updateEnvironment(ctx, req)
}

func TestUpdateProject_SendsProjectIDAndNameAndReturnsProject(t *testing.T) {
	// Arrange
	var gotReq *projectv1.UpdateProjectRequest
	client := newTestClient(t, &mockUpdateServer{
		updateProject: func(_ context.Context, req *projectv1.UpdateProjectRequest) (*projectv1.Project, error) {
			gotReq = req
			return &projectv1.Project{ProjectId: req.ProjectId, Name: req.GetResource().GetName()}, nil
		},
	})

	// Act
	got, err := client.UpdateProject(context.Background(), "p1", "renamed", "e1")

	// Assert
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.GetResource().GetEtag() != "e1" || gotReq.GetResource().GetName() != "renamed" || strings.Join(gotReq.GetUpdateMask().GetPaths(), ",") != "name" {
		t.Errorf("server received %+v, want ProjectId=p1, resource.name=renamed, update_mask=name", gotReq)
	}
	if got.ProjectId != "p1" || got.Name != "renamed" {
		t.Errorf("UpdateProject() = %+v, want Id=p1 Name=renamed", got)
	}
}

func TestUpdateProject_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockUpdateServer{
		updateProject: func(context.Context, *projectv1.UpdateProjectRequest) (*projectv1.Project, error) {
			return nil, status.Error(codes.FailedPrecondition, "project is not active")
		},
	})

	// Act
	_, err := client.UpdateProject(context.Background(), "p1", "renamed", "e1")

	// Assert
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
}

func TestUpdateEnvironment_SendsIDsAndNameAndReturnsEnvironment(t *testing.T) {
	// Arrange
	var gotReq *projectv1.UpdateEnvironmentRequest
	client := newTestClient(t, &mockUpdateServer{
		updateEnvironment: func(_ context.Context, req *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error) {
			gotReq = req
			return &projectv1.Environment{EnvironmentId: req.EnvironmentId, ProjectId: req.ProjectId, Name: req.GetResource().GetName()}, nil
		},
	})

	// Act
	got, err := client.UpdateEnvironment(context.Background(), &projectv1.UpdateEnvironmentRequest{
		ProjectId: "p1", EnvironmentId: "e1", Resource: &projectv1.Environment{Name: "qa"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})

	// Assert
	if err != nil {
		t.Fatalf("UpdateEnvironment: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.EnvironmentId != "e1" || gotReq.GetResource().GetName() != "qa" {
		t.Errorf("server received %+v, want ProjectId=p1 EnvironmentId=e1 resource.name=qa", gotReq)
	}
	if got.EnvironmentId != "e1" || got.Name != "qa" {
		t.Errorf("UpdateEnvironment() = %+v, want Id=e1 Name=qa", got)
	}
}

func TestUpdateEnvironment_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockUpdateServer{
		updateEnvironment: func(context.Context, *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error) {
			return nil, status.Error(codes.AlreadyExists, "name taken")
		},
	})

	// Act
	_, err := client.UpdateEnvironment(context.Background(), &projectv1.UpdateEnvironmentRequest{
		ProjectId: "p1", EnvironmentId: "e1", Resource: &projectv1.Environment{Name: "qa"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})

	// Assert
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("err = %v, want AlreadyExists", err)
	}
}
