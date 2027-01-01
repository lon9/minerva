package project_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/services/project"
)

// fakeEnvironmentRepo is an in-memory double for the subset of
// *projectrepo.EnvironmentRepository *project.EnvironmentService needs.
type fakeEnvironmentRepo struct {
	createResult                      projectrepo.Environment
	createErr                         error
	gotCreateProjectID, gotCreateName string
	gotCreateLabels                   map[string]string

	listResult       []projectrepo.Environment
	listErr          error
	gotListProjectID string

	getResult projectrepo.Environment
	getErr    error
	gotGetID  string

	deleteErr   error
	gotDeleteID string

	updateNameResult      projectrepo.Environment
	updateNameErr         error
	gotUpdateNameID       string
	gotUpdateNameName     string
	gotUpdateNameLabels   map[string]string
	gotUpdateNameIfUpdate time.Time
	gotListName           string
}

func (f *fakeEnvironmentRepo) Update(_ context.Context, id, name string, labels map[string]string, ifUpdatedAt time.Time) (projectrepo.Environment, error) {
	f.gotUpdateNameID, f.gotUpdateNameName, f.gotUpdateNameLabels, f.gotUpdateNameIfUpdate = id, name, labels, ifUpdatedAt
	if f.updateNameErr != nil {
		return projectrepo.Environment{}, f.updateNameErr
	}
	return f.updateNameResult, nil
}

func (f *fakeEnvironmentRepo) CreateOwned(ctx context.Context, projectID, taskID, name string, labels map[string]string) (projectrepo.Environment, error) {
	e, err := f.Create(ctx, projectID, name, labels)
	e.TaskID = taskID
	return e, err
}

func (f *fakeEnvironmentRepo) Create(_ context.Context, projectID, name string, labels map[string]string) (projectrepo.Environment, error) {
	f.gotCreateProjectID, f.gotCreateName, f.gotCreateLabels = projectID, name, labels
	if f.createErr != nil {
		return projectrepo.Environment{}, f.createErr
	}
	return f.createResult, nil
}

func (f *fakeEnvironmentRepo) ListByProject(_ context.Context, projectID, name string) ([]projectrepo.Environment, error) {
	f.gotListProjectID, f.gotListName = projectID, name
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResult, nil
}

func (f *fakeEnvironmentRepo) Get(_ context.Context, id string) (projectrepo.Environment, error) {
	f.gotGetID = id
	if f.getErr != nil {
		return projectrepo.Environment{}, f.getErr
	}
	return f.getResult, nil
}

func (f *fakeEnvironmentRepo) Delete(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.deleteErr
}

func TestEnvironmentService_CreateEnvironment_DelegatesToRepository(t *testing.T) {
	repo := &fakeEnvironmentRepo{createResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "production"}}
	svc := project.NewEnvironmentService(repo)

	got, err := svc.CreateEnvironment(context.Background(), "proj-1", "production", nil)
	if err != nil {
		t.Fatalf("CreateEnvironment: %v", err)
	}
	if !reflect.DeepEqual(got, repo.createResult) {
		t.Fatalf("got %+v, want %+v", got, repo.createResult)
	}
	if repo.gotCreateProjectID != "proj-1" || repo.gotCreateName != "production" {
		t.Fatalf("Create called with project=%q name=%q, want proj-1/production", repo.gotCreateProjectID, repo.gotCreateName)
	}
}

func TestEnvironmentService_CreateEnvironment_PropagatesRepositoryError(t *testing.T) {
	wantErr := errors.New("duplicate name")
	repo := &fakeEnvironmentRepo{createErr: wantErr}
	svc := project.NewEnvironmentService(repo)

	_, err := svc.CreateEnvironment(context.Background(), "proj-1", "production", nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestEnvironmentService_ListEnvironments_DelegatesToRepository(t *testing.T) {
	repo := &fakeEnvironmentRepo{listResult: []projectrepo.Environment{{ID: "env-1", ProjectID: "proj-1", Name: "production"}}}
	svc := project.NewEnvironmentService(repo)

	got, err := svc.ListEnvironments(context.Background(), "proj-1", "staging")
	if err != nil {
		t.Fatalf("ListEnvironments: %v", err)
	}
	if len(got) != 1 || got[0].ID != "env-1" {
		t.Fatalf("got %+v, want 1 environment env-1", got)
	}
	if repo.gotListName != "staging" {
		t.Fatalf("ListByProject called with name %q, want staging", repo.gotListName)
	}
	if repo.gotListProjectID != "proj-1" {
		t.Fatalf("ListByProject called with %q, want proj-1", repo.gotListProjectID)
	}
}

func TestEnvironmentService_GetEnvironment_DelegatesToRepository(t *testing.T) {
	repo := &fakeEnvironmentRepo{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "production"}}
	svc := project.NewEnvironmentService(repo)

	got, err := svc.GetEnvironment(context.Background(), "env-1")
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if !reflect.DeepEqual(got, repo.getResult) {
		t.Fatalf("got %+v, want %+v", got, repo.getResult)
	}
	if repo.gotGetID != "env-1" {
		t.Fatalf("Get called with %q, want env-1", repo.gotGetID)
	}
}

func TestEnvironmentService_GetEnvironment_PropagatesRepositoryError(t *testing.T) {
	wantErr := errors.New("not found")
	repo := &fakeEnvironmentRepo{getErr: wantErr}
	svc := project.NewEnvironmentService(repo)

	_, err := svc.GetEnvironment(context.Background(), "env-1")
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestEnvironmentService_DeleteEnvironment_DelegatesToRepository(t *testing.T) {
	repo := &fakeEnvironmentRepo{}
	svc := project.NewEnvironmentService(repo)

	err := svc.DeleteEnvironment(context.Background(), "env-1")
	if err != nil {
		t.Fatalf("DeleteEnvironment: %v", err)
	}
	if repo.gotDeleteID != "env-1" {
		t.Fatalf("Delete called with %q, want env-1", repo.gotDeleteID)
	}
}

func TestEnvironmentService_UpdateEnvironment_DelegatesToRepository(t *testing.T) {
	// Arrange
	repo := &fakeEnvironmentRepo{updateNameResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "qa"}}
	svc := project.NewEnvironmentService(repo)

	// Act
	readAt := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	got, err := svc.UpdateEnvironment(context.Background(), "env-1", "qa", nil, readAt)

	// Assert
	if err != nil {
		t.Fatalf("UpdateEnvironment: %v", err)
	}
	if !repo.gotUpdateNameIfUpdate.Equal(readAt) {
		t.Fatalf("UpdateName ifUpdatedAt = %v, want %v", repo.gotUpdateNameIfUpdate, readAt)
	}
	if repo.gotUpdateNameID != "env-1" || repo.gotUpdateNameName != "qa" || got.Name != "qa" {
		t.Fatalf("UpdateName(%q, %q) returned %+v, want env-1/qa and the renamed environment", repo.gotUpdateNameID, repo.gotUpdateNameName, got)
	}
}

func TestEnvironmentService_UpdateEnvironment_PropagatesRepositoryError(t *testing.T) {
	repo := &fakeEnvironmentRepo{updateNameErr: projectrepo.ErrNameTaken}
	svc := project.NewEnvironmentService(repo)

	_, err := svc.UpdateEnvironment(context.Background(), "env-1", "qa", nil, time.Time{})

	if !errors.Is(err, projectrepo.ErrNameTaken) {
		t.Fatalf("UpdateEnvironment = %v, want ErrNameTaken", err)
	}
}

func TestEnvironmentService_UpdateEnvironment_MapsAStaleRowToAnEtagMismatch(t *testing.T) {
	repo := &fakeEnvironmentRepo{updateNameErr: projectrepo.ErrStale}
	svc := project.NewEnvironmentService(repo)

	_, err := svc.UpdateEnvironment(context.Background(), "env-1", "qa", nil, time.Time{})

	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("UpdateEnvironment = %v, want etag.ErrMismatch", err)
	}
}
