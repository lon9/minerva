package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// fakeProjectService is an in-memory double for the subset of
// *project.Service the Connect handler needs.
type fakeProjectService struct {
	err error

	undeleteResult projectrepo.Project
	undeleteErr    error
	gotUndeleteID  string

	createResult      projectrepo.Project
	gotCreateName     string
	gotCreateCreateBy string
	gotCreateOrgID    string

	getProjectResult projectrepo.Project
	gotGetID         string

	listResult            []projectrepo.Project
	listNextToken         string
	gotListCallerID       string
	gotListOrganizationID string

	gotDeleteID string

	updateResult  projectrepo.Project
	updateErr     error
	gotUpdateID   string
	gotUpdateName string
	gotUpdateEtag string
	updateCalls   int
}

func (f *fakeProjectService) UpdateProject(_ context.Context, id, name, tag string) (projectrepo.Project, error) {
	f.updateCalls++
	f.gotUpdateID, f.gotUpdateName = id, name
	f.gotUpdateEtag = tag
	if f.updateErr != nil {
		return projectrepo.Project{}, f.updateErr
	}
	return f.updateResult, nil
}

func (f *fakeProjectService) CreateProject(_ context.Context, name, createdBy, organizationID string) (projectrepo.Project, error) {
	f.gotCreateName, f.gotCreateCreateBy, f.gotCreateOrgID = name, createdBy, organizationID
	if f.err != nil {
		return projectrepo.Project{}, f.err
	}
	return f.createResult, nil
}

func (f *fakeProjectService) GetProject(_ context.Context, id string) (projectrepo.Project, error) {
	f.gotGetID = id
	if f.err != nil {
		return projectrepo.Project{}, f.err
	}
	return f.getProjectResult, nil
}

func (f *fakeProjectService) ListProjects(_ context.Context, callerID, organizationID string, _ int, _ string) ([]projectrepo.Project, string, error) {
	f.gotListCallerID, f.gotListOrganizationID = callerID, organizationID
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func (f *fakeProjectService) UndeleteProject(_ context.Context, id string) (projectrepo.Project, error) {
	f.gotUndeleteID = id
	if f.undeleteErr != nil {
		return projectrepo.Project{}, f.undeleteErr
	}
	return f.undeleteResult, nil
}

func (f *fakeProjectService) DeleteProject(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.err
}

func newProjectTestServer(projects *fakeProjectService) *project.Server {
	return project.NewServer(projects, &fakeEnvironmentService{}, &fakeServiceEnablementService{}, newAllowAllPermissionChecker())
}

func newProjectTestServerWithAuthz(projects *fakeProjectService, authz *fakePermissionChecker) *project.Server {
	return project.NewServer(projects, &fakeEnvironmentService{}, &fakeServiceEnablementService{}, authz)
}

func withCallerHeaders[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func TestServer_CreateProject_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	created := time.Unix(5000, 0)
	projects := &fakeProjectService{createResult: projectrepo.Project{
		ID: "proj-1", Name: "my-app", CreatedBy: "user-1", OrganizationID: "9b2f6d3c-5a41-4c7e-8e10-3d5f7a9c1b24", CreatedAt: created, UpdatedAt: created,
	}}
	s := newProjectTestServer(projects)

	// Act
	resp, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app", OrganizationId: "9b2f6d3c-5a41-4c7e-8e10-3d5f7a9c1b24"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if projects.gotCreateName != "my-app" || projects.gotCreateCreateBy != "user-1" || projects.gotCreateOrgID != "9b2f6d3c-5a41-4c7e-8e10-3d5f7a9c1b24" {
		t.Fatalf("CreateProject called with name=%q createdBy=%q organizationId=%q, want my-app/user-1/9b2f6d3c-5a41-4c7e-8e10-3d5f7a9c1b24", projects.gotCreateName, projects.gotCreateCreateBy, projects.gotCreateOrgID)
	}
	if resp.GetProjectId() != "proj-1" || resp.GetName() != "my-app" || resp.GetCreatedBy() != "user-1" {
		t.Fatalf("resp = %+v, want id=proj-1 name=my-app created_by=user-1", resp)
	}
	if !resp.GetCreateTime().AsTime().Equal(created) {
		t.Fatalf("resp.CreatedAt = %v, want %v", resp.GetCreateTime().AsTime(), created)
	}
}

func TestServer_CreateProject_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), &projectv1.CreateProjectRequest{Name: "my-app"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if projects.gotCreateName != "" {
		t.Fatalf("expected CreateProject not to be called, but it was called with name=%q", projects.gotCreateName)
	}
}

// TestServer_CreateProject_MapsErrNotOrganizationMemberToConnectCodePermissionDenied
// covers ADR-0058 Decision 4: a caller who isn't a member of the requested
// organization_id must see PermissionDenied, not an opaque Internal error.
func TestServer_CreateProject_MapsErrNotOrganizationMemberToConnectCodePermissionDenied(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{err: project.ErrNotOrganizationMember}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app", OrganizationId: "9b2f6d3c-5a41-4c7e-8e10-3d5f7a9c1b24"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

// A malformed organization_id (a name typed where the id goes, say) is the caller's mistake: it
// must be refused up front, not forwarded to the Organization Service where Postgres rejects it as
// an internal error (found on Kind, TST-16).
func TestServer_CreateProject_RejectsAMalformedOrganizationIDAsInvalidArgument(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app", OrganizationId: "acme-org"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want a connect.Error with CodeInvalidArgument", err)
	}
	if projects.gotCreateName != "" {
		t.Fatalf("CreateProject was called with name=%q, want it refused before the service", projects.gotCreateName)
	}
}

func TestServer_GetProject_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	s := newProjectTestServer(projects)

	// Act
	resp, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if resp.GetProjectId() != "proj-1" || resp.GetName() != "my-app" {
		t.Fatalf("resp = %+v, want id=proj-1 name=my-app", resp)
	}
	if projects.gotGetID != "proj-1" {
		t.Fatalf("GetProject called with %q, want proj-1", projects.gotGetID)
	}
}

func TestServer_GetProject_ChecksPermissionAgainstRequestedProject(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	authz := newAllowAllPermissionChecker()
	s := newProjectTestServerWithAuthz(projects, authz)

	// Act
	_, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionProjectRead {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionProjectRead)
	}
	if authz.GotPrincipal.GetPrincipalId() != "user-1" {
		t.Fatalf("CheckPermission called with principal %+v, want id=user-1", authz.GotPrincipal)
	}
}

func TestServer_GetProject_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1"}}
	s := newProjectTestServerWithAuthz(projects, newDenyAllPermissionChecker())

	// Act
	_, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if projects.gotGetID != "" {
		t.Fatalf("expected GetProject not to be called on the underlying service, but it was called with %q", projects.gotGetID)
	}
}

func TestServer_GetProject_FailsClosedWhenCheckPermissionErrors(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	authz.Err = errors.New("authz backend unreachable")
	s := newProjectTestServerWithAuthz(projects, authz)

	// Act
	_, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied (fail-closed), got %v", err, err)
	}
}

func TestServer_GetProject_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newProjectTestServerWithAuthz(projects, authz)

	// Act
	_, err := s.GetProject(connecttest.WithRequest(t, context.Background(), &projectv1.GetProjectRequest{ProjectId: "proj-1"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called without a principal, but it was called %d times", authz.Calls)
	}
}

func TestServer_GetProject_MapsNotFoundToConnectCodeNotFound(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{err: projectrepo.ErrNotFound}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "missing"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
}

func TestServer_ListProjects_TranslatesResponse(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{
		listResult:    []projectrepo.Project{{ID: "proj-1", Name: "my-app"}},
		listNextToken: "next",
	}
	s := newProjectTestServer(projects)

	// Act
	resp, err := s.ListProjects(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListProjectsRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(resp.GetProjects()) != 1 || resp.GetProjects()[0].GetProjectId() != "proj-1" || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 1 project proj-1 and next_page_token=next", resp)
	}
	if projects.gotListCallerID != "user-1" {
		t.Fatalf("ListProjects called with callerID=%q, want user-1", projects.gotListCallerID)
	}
}

// TestServer_ListProjects_PassesOrganizationIDThrough covers the web
// console's OrganizationSwitcher/ProjectSwitcher pairing: the RPC must pass
// a requested organization_id filter through to the underlying service
// rather than dropping it.
func TestServer_ListProjects_PassesOrganizationIDThrough(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{listResult: []projectrepo.Project{{ID: "proj-1"}}}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.ListProjects(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListProjectsRequest{OrganizationId: "org-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if projects.gotListOrganizationID != "org-1" {
		t.Fatalf("ListProjects called with organizationID=%q, want org-1", projects.gotListOrganizationID)
	}
}

// TestServer_ListProjects_RejectsMissingPrincipalHeaderAsUnauthenticated
// covers ADR-0058 Decision 5: ListProjects now resolves the caller's
// identity to scope results by Organization membership, so - like every
// other RPC in this Server - it can no longer be called without a
// ForwardAuth principal header.
func TestServer_ListProjects_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.ListProjects(connecttest.WithRequest(t, context.Background(), &projectv1.ListProjectsRequest{}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
	if projects.gotListCallerID != "" {
		t.Fatalf("expected ListProjects not to be called on the underlying service, but it was called with callerID=%q", projects.gotListCallerID)
	}
}

func TestServer_DeleteProject_TranslatesRequest(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if projects.gotDeleteID != "proj-1" {
		t.Fatalf("DeleteProject called with %q, want proj-1", projects.gotDeleteID)
	}
}

func TestServer_DeleteProject_ChecksPermissionAgainstRequestedProject(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	authz := newAllowAllPermissionChecker()
	s := newProjectTestServerWithAuthz(projects, authz)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionProjectDelete {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionProjectDelete)
	}
}

func TestServer_DeleteProject_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{}
	s := newProjectTestServerWithAuthz(projects, newDenyAllPermissionChecker())

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if projects.gotDeleteID != "" {
		t.Fatalf("expected DeleteProject not to be called on the underlying service, but it was called with %q", projects.gotDeleteID)
	}
}
