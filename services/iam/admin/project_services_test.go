package admin_test

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/projectservices"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeProjectServicesStore struct {
	applied []string // "project:svc1,svc2@version"
	err     error
}

func (f *fakeProjectServicesStore) Apply(_ context.Context, projectID string, services []string, version int64) error {
	if f.err != nil {
		return f.err
	}
	sorted := append([]string(nil), services...)
	sort.Strings(sorted)
	f.applied = append(f.applied, projectID+":"+strings.Join(sorted, ",")+"@"+strconv.FormatInt(version, 10))
	return nil
}

func TestProjectServicesService_ApplyStoresTheSetThenInvalidatesTheProjectCache(t *testing.T) {
	// Arrange
	store := &fakeProjectServicesStore{}
	inv := &recordingInvalidator{}
	svc := admin.NewProjectServicesService(store, inv)

	// Act
	err := svc.Apply(context.Background(), projectservices.Event{ProjectID: "p1", EnabledServices: []string{"storage", "config"}, Version: 4})

	// Assert
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(store.applied) != 1 || store.applied[0] != "p1:config,storage@4" {
		t.Fatalf("applied = %v", store.applied)
	}
	if len(inv.projects) != 1 || inv.projects[0] != "p1" {
		t.Fatalf("invalidated = %v", inv.projects)
	}
}

func TestProjectServicesService_ApplyAnEmptySetStoresItAndInvalidates(t *testing.T) {
	// Arrange: the last service was disabled; the cached permissions must go too.
	store := &fakeProjectServicesStore{}
	inv := &recordingInvalidator{}
	svc := admin.NewProjectServicesService(store, inv)

	// Act
	err := svc.Apply(context.Background(), projectservices.Event{ProjectID: "p1", Version: 5})

	// Assert
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(store.applied) != 1 || store.applied[0] != "p1:@5" {
		t.Fatalf("applied = %v", store.applied)
	}
	if len(inv.projects) != 1 {
		t.Fatalf("invalidated = %v, want the project", inv.projects)
	}
}

func TestProjectServicesService_ApplyFailsWithoutInvalidatingWhenTheStoreFails(t *testing.T) {
	// Arrange: returning an error makes the bus redeliver the event.
	store := &fakeProjectServicesStore{err: errors.New("db down")}
	inv := &recordingInvalidator{}
	svc := admin.NewProjectServicesService(store, inv)

	// Act
	err := svc.Apply(context.Background(), projectservices.Event{ProjectID: "p1", EnabledServices: []string{"storage"}, Version: 1})

	// Assert
	if err == nil {
		t.Fatal("Apply succeeded although the store failed")
	}
	if len(inv.projects) != 0 {
		t.Fatalf("invalidated %v despite the store failure", inv.projects)
	}
}

func TestProjectServicesService_ApplyFailsWhenInvalidatingFailsSoTheEventIsRedelivered(t *testing.T) {
	// Arrange: stored, but the stale L2 entries would keep the old mask.
	store := &fakeProjectServicesStore{}
	inv := &recordingInvalidator{err: errors.New("valkey down")}
	svc := admin.NewProjectServicesService(store, inv)

	// Act
	err := svc.Apply(context.Background(), projectservices.Event{ProjectID: "p1", EnabledServices: []string{"storage"}, Version: 1})

	// Assert
	if err == nil {
		t.Fatal("Apply succeeded although invalidating the cache failed")
	}
}
