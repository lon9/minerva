package admin_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin"
)

// deletionLog records the order in which ProjectDeletionService touches its
// collaborators.
type deletionLog struct{ steps []string }

func (l *deletionLog) add(step string) { l.steps = append(l.steps, step) }

// fakeProjectServiceAccounts hands out at most two accounts per List call, so
// the service must page until the project has none left.
type fakeProjectServiceAccounts struct {
	log       *deletionLog
	remaining []repo.ServiceAccount
	deleteErr map[string]error
}

func (f *fakeProjectServiceAccounts) List(_ context.Context, _ string, _ int, _ string) ([]repo.ServiceAccount, string, error) {
	page := f.remaining
	if len(page) > 2 {
		page = page[:2]
	}
	return page, "", nil
}

func (f *fakeProjectServiceAccounts) Delete(_ context.Context, id string) error {
	f.log.add("delete-sa:" + id)
	if err := f.deleteErr[id]; err != nil {
		return err
	}
	for i, a := range f.remaining {
		if a.ID == id {
			f.remaining = append(f.remaining[:i:i], f.remaining[i+1:]...)
			break
		}
	}
	return nil
}

type fakeProjectAuthorizationData struct {
	log *deletionLog
	err error
}

func (f *fakeProjectAuthorizationData) DeleteAuthorizationData(_ context.Context, projectID string) error {
	f.log.add("delete-auth-data:" + projectID)
	return f.err
}

type loggingInvalidator struct {
	log *deletionLog
	err error
}

func (i *loggingInvalidator) InvalidateProject(_ context.Context, projectID string) error {
	i.log.add("invalidate:" + projectID)
	return i.err
}

type projectDeletionFixture struct {
	svc      *admin.ProjectDeletionService
	log      *deletionLog
	accounts *fakeProjectServiceAccounts
	data     *fakeProjectAuthorizationData
	cache    *loggingInvalidator
}

func newProjectDeletionFixture(accounts []repo.ServiceAccount) projectDeletionFixture {
	log := &deletionLog{}
	f := projectDeletionFixture{
		log:      log,
		accounts: &fakeProjectServiceAccounts{log: log, remaining: accounts, deleteErr: map[string]error{}},
		data:     &fakeProjectAuthorizationData{log: log},
		cache:    &loggingInvalidator{log: log},
	}
	f.svc = admin.NewProjectDeletionService(f.accounts, f.data, f.cache)
	return f
}

func TestProjectDeletionService_DeleteProjectData_DeletesEveryServiceAccountThenTheAuthorizationDataThenInvalidatesTheCache(t *testing.T) {
	// Arrange
	f := newProjectDeletionFixture([]repo.ServiceAccount{{ID: "sa-1"}, {ID: "sa-2"}, {ID: "sa-3"}})

	// Act
	err := f.svc.DeleteProjectData(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteProjectData: %v", err)
	}
	want := []string{"delete-sa:sa-1", "delete-sa:sa-2", "delete-sa:sa-3", "delete-auth-data:p1", "invalidate:p1"}
	if !reflect.DeepEqual(f.log.steps, want) {
		t.Errorf("steps = %v, want %v", f.log.steps, want)
	}
}

func TestProjectDeletionService_DeleteProjectData_SucceedsForAProjectWithNoData(t *testing.T) {
	// Arrange
	f := newProjectDeletionFixture(nil)

	// Act
	err := f.svc.DeleteProjectData(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteProjectData: %v", err)
	}
	want := []string{"delete-auth-data:p1", "invalidate:p1"}
	if !reflect.DeepEqual(f.log.steps, want) {
		t.Errorf("steps = %v, want %v", f.log.steps, want)
	}
}

func TestProjectDeletionService_DeleteProjectData_ToleratesAServiceAccountThatVanishedMeanwhile(t *testing.T) {
	// Arrange (a concurrent deletion removes sa-1 between List and Delete)
	f := newProjectDeletionFixture([]repo.ServiceAccount{{ID: "sa-1"}})
	f.accounts.deleteErr["sa-1"] = repo.ErrNotFound
	vanishing := &vanishingServiceAccounts{fakeProjectServiceAccounts: f.accounts}
	svc := admin.NewProjectDeletionService(vanishing, f.data, f.cache)

	// Act
	err := svc.DeleteProjectData(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteProjectData: %v", err)
	}
}

// vanishingServiceAccounts drops the account once Delete reports ErrNotFound,
// as a concurrent deleter would have.
type vanishingServiceAccounts struct{ *fakeProjectServiceAccounts }

func (v *vanishingServiceAccounts) Delete(ctx context.Context, id string) error {
	err := v.fakeProjectServiceAccounts.Delete(ctx, id)
	if errors.Is(err, repo.ErrNotFound) {
		v.remaining = nil
	}
	return err
}

func TestProjectDeletionService_DeleteProjectData_StopsWhenAServiceAccountCannotBeDeleted(t *testing.T) {
	// Arrange
	f := newProjectDeletionFixture([]repo.ServiceAccount{{ID: "sa-1"}})
	hydraDown := errors.New("hydra unavailable")
	f.accounts.deleteErr["sa-1"] = hydraDown

	// Act
	err := f.svc.DeleteProjectData(context.Background(), "p1")

	// Assert
	if !errors.Is(err, hydraDown) {
		t.Fatalf("err = %v, want it to wrap %v", err, hydraDown)
	}
	for _, step := range f.log.steps {
		if step == "delete-auth-data:p1" || step == "invalidate:p1" {
			t.Errorf("ran %q after a service account deletion failed", step)
		}
	}
}

func TestProjectDeletionService_DeleteProjectData_DoesNotInvalidateWhenTheAuthorizationDataStays(t *testing.T) {
	// Arrange
	f := newProjectDeletionFixture(nil)
	f.data.err = errors.New("postgres unavailable")

	// Act
	err := f.svc.DeleteProjectData(context.Background(), "p1")

	// Assert
	if !errors.Is(err, f.data.err) {
		t.Fatalf("err = %v, want it to wrap %v", err, f.data.err)
	}
	for _, step := range f.log.steps {
		if step == "invalidate:p1" {
			t.Errorf("invalidated the cache although the authorization data was not deleted")
		}
	}
}

func TestProjectDeletionService_DeleteProjectData_FailsWhenTheCacheCannotBeInvalidated(t *testing.T) {
	// Arrange (a stale L2 entry would keep granting access, so the cascade must retry)
	f := newProjectDeletionFixture(nil)
	f.cache.err = errors.New("valkey unavailable")

	// Act
	err := f.svc.DeleteProjectData(context.Background(), "p1")

	// Assert
	if !errors.Is(err, f.cache.err) {
		t.Fatalf("err = %v, want it to wrap %v", err, f.cache.err)
	}
}

func TestProjectDeletionService_DeleteProjectData_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	f := newProjectDeletionFixture(nil)

	// Act
	err := f.svc.DeleteProjectData(context.Background(), "")

	// Assert
	if err == nil {
		t.Fatal("DeleteProjectData(\"\") = nil, want an error")
	}
	if len(f.log.steps) != 0 {
		t.Errorf("touched collaborators for an empty project id: %v", f.log.steps)
	}
}
