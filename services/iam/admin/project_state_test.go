package admin_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/lon9/minerva/pkg/projectstate"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeProjectStateStore struct {
	applied []string // "project:STATE@version"
	err     error
}

func (f *fakeProjectStateStore) Apply(_ context.Context, projectID, state string, version int64) error {
	if f.err != nil {
		return f.err
	}
	f.applied = append(f.applied, projectID+":"+state+"@"+strconv.FormatInt(version, 10))
	return nil
}

type recordingInvalidator struct {
	projects []string
	err      error
}

func (r *recordingInvalidator) InvalidateProject(_ context.Context, projectID string) error {
	r.projects = append(r.projects, projectID)
	return r.err
}

func TestProjectStateService_ApplyStoresTheStateThenInvalidatesTheProjectCache(t *testing.T) {
	// Arrange
	store := &fakeProjectStateStore{}
	inv := &recordingInvalidator{}
	svc := admin.NewProjectStateService(store, inv)

	// Act
	err := svc.Apply(context.Background(), projectstate.Event{ProjectID: "p1", State: projectstate.Deleting, Version: 4})

	// Assert
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(store.applied) != 1 || store.applied[0] != "p1:DELETING@4" {
		t.Fatalf("applied = %v", store.applied)
	}
	if len(inv.projects) != 1 || inv.projects[0] != "p1" {
		t.Fatalf("invalidated = %v", inv.projects)
	}
}

func TestProjectStateService_ApplyFailsWithoutInvalidatingWhenTheStoreFails(t *testing.T) {
	// Arrange: returning an error makes the bus redeliver the event.
	store := &fakeProjectStateStore{err: errors.New("db down")}
	inv := &recordingInvalidator{}
	svc := admin.NewProjectStateService(store, inv)

	// Act
	err := svc.Apply(context.Background(), projectstate.Event{ProjectID: "p1", State: projectstate.Deleting, Version: 1})

	// Assert
	if err == nil {
		t.Fatal("Apply swallowed the store error")
	}
	if len(inv.projects) != 0 {
		t.Fatalf("invalidated %v although nothing was stored", inv.projects)
	}
}

func TestProjectStateService_ApplyFailsWhenInvalidationFailsSoTheEventIsRedelivered(t *testing.T) {
	store := &fakeProjectStateStore{}
	inv := &recordingInvalidator{err: errors.New("valkey down")}
	svc := admin.NewProjectStateService(store, inv)

	err := svc.Apply(context.Background(), projectstate.Event{ProjectID: "p1", State: projectstate.DeleteRequested, Version: 1})

	if err == nil {
		t.Fatal("Apply swallowed the invalidation error; a stale L2 entry would never self-correct")
	}
}
