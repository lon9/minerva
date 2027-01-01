package project_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

// fakeEnvironmentService is an in-memory double for the subset of
// *project.EnvironmentService the Connect handler needs.
type fakeEnvironmentService struct {
	err error

	createResult       projectrepo.Environment
	gotCreateProjectID string
	gotCreateName      string
	gotCreateLabels    map[string]string
	gotCreateTaskID    string

	listResult       []projectrepo.Environment
	gotListProjectID string
	gotListName      string

	getResult projectrepo.Environment
	getErr    error
	gotGetID  string

	gotDeleteID string

	updateResult         projectrepo.Environment
	updateErr            error
	gotUpdateID          string
	gotUpdateName        string
	gotUpdateLabels      map[string]string
	gotUpdateIfUpdatedAt time.Time
	updateCalls          int
}

func (f *fakeEnvironmentService) UpdateEnvironment(_ context.Context, id, name string, labels map[string]string, ifUpdatedAt time.Time) (projectrepo.Environment, error) {
	f.updateCalls++
	f.gotUpdateID, f.gotUpdateName, f.gotUpdateLabels, f.gotUpdateIfUpdatedAt = id, name, labels, ifUpdatedAt
	if f.updateErr != nil {
		return projectrepo.Environment{}, f.updateErr
	}
	return f.updateResult, nil
}

func (f *fakeEnvironmentService) CreateEnvironment(_ context.Context, projectID, name string, labels map[string]string) (projectrepo.Environment, error) {
	f.gotCreateProjectID, f.gotCreateName, f.gotCreateLabels = projectID, name, labels
	if f.err != nil {
		return projectrepo.Environment{}, f.err
	}
	return f.createResult, nil
}

func (f *fakeEnvironmentService) CreateOwnedEnvironment(ctx context.Context, projectID, taskID, name string, labels map[string]string) (projectrepo.Environment, error) {
	f.gotCreateTaskID = taskID
	return f.CreateEnvironment(ctx, projectID, name, labels)
}

func (f *fakeEnvironmentService) ListEnvironments(_ context.Context, projectID, name string) ([]projectrepo.Environment, error) {
	f.gotListProjectID, f.gotListName = projectID, name
	if f.err != nil {
		return nil, f.err
	}
	return f.listResult, nil
}

func (f *fakeEnvironmentService) GetEnvironment(_ context.Context, id string) (projectrepo.Environment, error) {
	f.gotGetID = id
	if f.getErr != nil {
		return projectrepo.Environment{}, f.getErr
	}
	return f.getResult, nil
}

func (f *fakeEnvironmentService) DeleteEnvironment(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.err
}

func newFullProjectTestServer(projects *fakeProjectService, environments *fakeEnvironmentService) *project.Server {
	return project.NewServer(projects, environments, &fakeServiceEnablementService{}, newAllowAllPermissionChecker())
}

func newFullProjectTestServerWithAuthz(projects *fakeProjectService, environments *fakeEnvironmentService, authz *fakePermissionChecker) *project.Server {
	return project.NewServer(projects, environments, &fakeServiceEnablementService{}, authz)
}

func TestServer_CreateEnvironment_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	created := time.Unix(6000, 0)
	environments := &fakeEnvironmentService{createResult: projectrepo.Environment{
		ID: "env-1", ProjectID: "proj-1", Name: "production", CreatedAt: created,
	}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateEnvironment: %v", err)
	}
	if environments.gotCreateProjectID != "proj-1" || environments.gotCreateName != "production" {
		t.Fatalf("CreateEnvironment called with project=%q name=%q, want proj-1/production", environments.gotCreateProjectID, environments.gotCreateName)
	}
	if resp.GetEnvironmentId() != "env-1" || resp.GetProjectId() != "proj-1" || resp.GetName() != "production" {
		t.Fatalf("resp = %+v, want id=env-1 project_id=proj-1 name=production", resp)
	}
	if !resp.GetCreateTime().AsTime().Equal(created) {
		t.Fatalf("resp.CreatedAt = %v, want %v", resp.GetCreateTime().AsTime(), created)
	}
}

func TestServer_CreateEnvironment_PropagatesServiceErrorAsInternal(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{err: errors.New("duplicate name")}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production"})))

	// Assert
	if _, ok := errors.AsType[*connect.Error](err); !ok {
		t.Fatalf("err = %v, want a connect.Error", err)
	}
}

func TestServer_CreateEnvironment_ChecksPermissionAgainstRequestedProject(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{createResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, authz)

	// Act
	_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateEnvironment: %v", err)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionEnvironmentCreate {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionEnvironmentCreate)
	}
}

func TestServer_CreateEnvironment_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{}
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, newDenyAllPermissionChecker())

	// Act
	_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if environments.gotCreateProjectID != "" {
		t.Fatalf("expected CreateEnvironment not to be called on the underlying service, but it was called with project=%q", environments.gotCreateProjectID)
	}
}

func TestServer_ListEnvironments_TranslatesResponse(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{listResult: []projectrepo.Environment{{ID: "env-1", ProjectID: "proj-1", Name: "production"}}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.ListEnvironments(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListEnvironmentsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListEnvironments: %v", err)
	}
	if len(resp.GetEnvironments()) != 1 || resp.GetEnvironments()[0].GetEnvironmentId() != "env-1" {
		t.Fatalf("resp = %+v, want 1 environment env-1", resp)
	}
	if environments.gotListProjectID != "proj-1" {
		t.Fatalf("ListEnvironments called with %q, want proj-1", environments.gotListProjectID)
	}
}

func TestServer_ListEnvironments_ChecksPermissionAgainstRequestedProject(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{listResult: []projectrepo.Environment{{ID: "env-1", ProjectID: "proj-1"}}}
	authz := newAllowAllPermissionChecker()
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, authz)

	// Act
	_, err := s.ListEnvironments(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListEnvironmentsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListEnvironments: %v", err)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionEnvironmentRead {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionEnvironmentRead)
	}
}

func TestServer_ListEnvironments_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{listResult: []projectrepo.Environment{{ID: "env-1", ProjectID: "proj-1"}}}
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, newDenyAllPermissionChecker())

	// Act
	_, err := s.ListEnvironments(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListEnvironmentsRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestServer_DeleteEnvironment_TranslatesRequest(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteEnvironment: %v", err)
	}
	if environments.gotDeleteID != "env-1" {
		t.Fatalf("DeleteEnvironment called with %q, want env-1", environments.gotDeleteID)
	}
}

func TestServer_DeleteEnvironment_ChecksPermissionOnTheRequestedProject(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, authz)

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteEnvironment: %v", err)
	}
	if environments.gotGetID != "env-1" {
		t.Fatalf("GetEnvironment called with %q, want env-1", environments.gotGetID)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionEnvironmentDelete {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionEnvironmentDelete)
	}
}

func TestServer_DeleteEnvironment_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, newDenyAllPermissionChecker())

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if environments.gotDeleteID != "" {
		t.Fatalf("expected DeleteEnvironment not to be called on the underlying service, but it was called with %q", environments.gotDeleteID)
	}
}

func TestServer_DeleteEnvironment_MapsMissingEnvironmentToNotFound(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getErr: projectrepo.ErrNotFound}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "missing"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
}

func TestServer_DeleteEnvironment_RefusesAnEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange: the caller may delete in proj-1, but env-2 belongs to proj-2.
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-2", ProjectID: "proj-2"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-2"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
	if environments.gotDeleteID != "" {
		t.Fatalf("expected DeleteEnvironment not to be called, but it was called with %q", environments.gotDeleteID)
	}
}

func TestServer_GetEnvironment_ReturnsEnvironmentBelongingToProject(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{
		ID: "env-1", ProjectID: "proj-1", Name: "production", CreatedAt: time.Unix(6000, 0),
	}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if environments.gotGetID != "env-1" {
		t.Fatalf("GetEnvironment resolved id %q, want env-1", environments.gotGetID)
	}
	if resp.GetEnvironmentId() != "env-1" || resp.GetProjectId() != "proj-1" || resp.GetName() != "production" {
		t.Fatalf("response = %v, want env-1/proj-1/production", resp)
	}
}

func TestServer_GetEnvironment_ReturnsNotFoundWhenEnvironmentBelongsToAnotherProject(t *testing.T) {
	// Arrange: the caller may hold project.environments.read on proj-1, but the
	// environment lives in proj-2. Answering NOT_FOUND (not PERMISSION_DENIED)
	// avoids confirming that the id exists elsewhere.
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-2"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
}

func TestServer_GetEnvironment_ReturnsNotFoundForMissingEnvironment(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getErr: projectrepo.ErrNotFound}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-x"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
}

func TestServer_GetEnvironment_ReturnsPermissionDeniedWithoutEnvironmentReadPermission(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	authz := newDenyAllPermissionChecker()
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, authz)

	// Act
	_, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if environments.gotGetID != "" {
		t.Fatalf("expected the environment not to be looked up before the permission check, but it was resolved for %q", environments.gotGetID)
	}
}

func TestServer_CreateEnvironment_MapsDuplicateNameToAlreadyExists(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{err: projectrepo.ErrNameTaken}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("err = %v, want CodeAlreadyExists", err)
	}
}

func TestServer_CreateEnvironment_RejectsEmptyOrBlankName(t *testing.T) {
	for _, name := range []string{"", "   "} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			environments := &fakeEnvironmentService{}
			s := newFullProjectTestServer(&fakeProjectService{}, environments)

			// Act
			_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: name})))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want CodeInvalidArgument", err)
			}
			if environments.gotCreateProjectID != "" {
				t.Fatalf("service CreateEnvironment called with project=%q, want no call", environments.gotCreateProjectID)
			}
		})
	}
}

func TestServer_CreateEnvironment_ChecksPermissionBeforeValidatingTheName(t *testing.T) {
	// Arrange: an unauthorised caller must not learn anything from validation.
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, &fakeEnvironmentService{}, newDenyAllPermissionChecker())

	// Act
	_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: " "})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want CodePermissionDenied (not InvalidArgument)", err)
	}
}

func TestServer_ListEnvironments_ForwardsTheNameFilter(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.ListEnvironments(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListEnvironmentsRequest{ProjectId: "proj-1", Name: "staging"})))

	// Assert
	if err != nil {
		t.Fatalf("ListEnvironments: %v", err)
	}
	if environments.gotListName != "staging" {
		t.Fatalf("service called with name %q, want staging", environments.gotListName)
	}
}

func TestServer_GetEnvironment_ReturnsAnEtagFromUpdatedAt(t *testing.T) {
	// Arrange
	updatedAt := time.Date(2026, 11, 1, 10, 0, 0, 123456000, time.UTC)
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", UpdatedAt: updatedAt}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if want := etag.FromTime(updatedAt); resp.GetEtag() != want || want == "" {
		t.Fatalf("etag = %q, want %q", resp.GetEtag(), want)
	}
}

func TestServer_DeleteEnvironment_MapsARefusedDeletionToFailedPrecondition(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{
		getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"},
		err:       fmt.Errorf("%w: databases db-1", project.ErrEnvironmentDeletionRefused),
	}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition (err %v)", connect.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "db-1") {
		t.Fatalf("err %q does not name the protected database", err)
	}
}

func TestServer_DeleteEnvironment_AnswersUnavailableForAnUnreachableBackend(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{
		getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"},
		err:       fmt.Errorf("notify application: %w: dial tcp 10.0.0.1:6443", project.ErrEnvironmentCleanupUnavailable),
	}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.DeleteEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert: retryable, and the internal address stays server side
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v, want CodeUnavailable", err)
	}
	if strings.Contains(err.Error(), "10.0.0.1") {
		t.Errorf("err = %q leaks the backend address", err)
	}
}
