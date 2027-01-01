package project_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/project"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeOrganizationLister struct {
	organizationv1.UnimplementedOrganizationServiceServer
}

func (fakeOrganizationLister) ListOrganizations(context.Context, *organizationv1.ListOrganizationsRequest) (*organizationv1.ListOrganizationsResponse, error) {
	return &organizationv1.ListOrganizationsResponse{Organizations: []*organizationv1.Organization{{OrganizationId: orgID, Name: "acme-org"}}}, nil
}

type fakeProjectServer struct {
	projectv1.UnimplementedProjectServiceServer

	created   *projectv1.Project
	project   *projectv1.Project
	deletedID string
	getErr    error
	deleteErr error
}

func (f *fakeProjectServer) CreateProject(ctx context.Context, req *projectv1.CreateProjectRequest) (*projectv1.Project, error) {
	f.created = &projectv1.Project{ProjectId: "proj-1", Name: req.Name, OrganizationId: req.OrganizationId}
	return f.created, nil
}

func (f *fakeProjectServer) GetProject(ctx context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.project, nil
}

func (f *fakeProjectServer) ListProjects(ctx context.Context, req *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
	return &projectv1.ListProjectsResponse{Projects: []*projectv1.Project{{ProjectId: "proj-1", Name: "acme"}}}, nil
}

func (f *fakeProjectServer) DeleteProject(ctx context.Context, req *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	f.deletedID = req.ProjectId
	return &projectv1.DeleteProjectResponse{}, nil
}

func TestProjectCreate_CreatesProject(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "create", "--name", "acme", "--organization", orgID)

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.Name != "acme" || fake.created.OrganizationId != orgID {
		t.Errorf("CreateProject got %+v, want name acme organization_id orgID", fake.created)
	}
	if !strings.Contains(stdout.String(), "proj-1") {
		t.Errorf("output = %q, want the new project's id", stdout.String())
	}
}

func TestProjectGet_PrintsProject(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{project: &projectv1.Project{ProjectId: "proj-1", Name: "acme"}}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "get", namedProjectID)

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "acme") {
		t.Errorf("output = %q, want the project's name", stdout.String())
	}
}

func TestProjectList_RendersResults(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "list")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "acme") {
		t.Errorf("output = %q, want the project listed", stdout.String())
	}
}

func TestProjectDelete_DeletesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "delete", namedProjectID, "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.deletedID != namedProjectID {
		t.Errorf("DeleteProject id = %q, want %s", fake.deletedID, namedProjectID)
	}
}

func TestProjectGet_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{getErr: status.Error(codes.NotFound, "no such project")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "get", namedProjectID)

	// Assert
	if err == nil {
		t.Fatal("execProjectCommand(get, not found): want error, got nil")
	}
}

func TestProjectDelete_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{deleteErr: status.Error(codes.PermissionDenied, "no project.delete")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "delete", namedProjectID, "--yes")

	// Assert
	if err == nil {
		t.Fatal("execProjectCommand(delete, permission denied): want error, got nil")
	}
}

func TestProjectDelete_SaysTheProjectIsRestorable(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "delete", namedProjectID, "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	if strings.Contains(out, "Deleted project") || !strings.Contains(out, "projects undelete "+namedProjectID) {
		t.Errorf("output = %q, want an acceptance notice naming undelete", out)
	}
}

func TestProjectCreate_ResolvesAnOrganizationName(t *testing.T) {
	// Arrange
	fake := &fakeProjectServer{}
	f, stdout := clitest.NewFactory(t, func(s *grpc.Server) {
		projectv1.RegisterProjectServiceServer(s, fake)
		organizationv1.RegisterOrganizationServiceServer(s, fakeOrganizationLister{})
	})

	// Act
	err := execProjectCommand(t, f, stdout, "projects", "create", "--name", "acme", "--organization", "acme-org")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.OrganizationId != orgID {
		t.Errorf("CreateProject got %+v, want organization_id %s", fake.created, orgID)
	}
}

func TestProjectCommands_WriteOneDocument(t *testing.T) {
	for _, tt := range []struct {
		args []string
		key  string
	}{
		{[]string{"create", "--name", "x", "--organization", "0f35b5d6-e9e3-4ab5-9133-3ce807536bce"}, "projectId"},
		{[]string{"get", "0f35b5d6-e9e3-4ab5-9133-3ce807536bce"}, "projectId"},
		{[]string{"delete", "0f35b5d6-e9e3-4ab5-9133-3ce807536bce", "--yes"}, ""},
	} {
		t.Run(tt.args[0], func(t *testing.T) {
			f, _ := newTestFactory(t, &fakeProjectServer{})

			stdout, _, err := clitest.ExecSplit(clitest.NewRootCmd(project.NewCommand(f)), append(append([]string{"projects"}, tt.args...), "-o", "json")...)

			if err != nil {
				t.Fatalf("err = %v", err)
			}
			doc := clitest.Document(t, stdout)
			if _, ok := doc[tt.key]; tt.key != "" && !ok {
				t.Errorf("document = %v, want the Project", doc)
			}
		})
	}
}
