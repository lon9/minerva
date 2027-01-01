package projectrepo_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
)

const enabledBy = "33333333-3333-3333-3333-333333333333"

type enablementFixture struct {
	projects    *projectrepo.ProjectRepository
	enablements *projectrepo.ServiceEnablementRepository
}

func newEnablementFixture(t *testing.T) enablementFixture {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	return enablementFixture{
		projects:    projectrepo.NewProjectRepository(pool),
		enablements: projectrepo.NewServiceEnablementRepository(pool),
	}
}

func (f enablementFixture) newProject(t *testing.T, name string) string {
	t.Helper()
	p, err := f.projects.Create(context.Background(), name, "u", "org-1")
	if err != nil {
		t.Fatalf("create project %s: %v", name, err)
	}
	return p.ID
}

func (f enablementFixture) enable(t *testing.T, projectID string, services ...string) {
	t.Helper()
	for _, s := range services {
		if _, err := f.enablements.Create(context.Background(), projectID, s, enabledBy); err != nil {
			t.Fatalf("enable %s: %v", s, err)
		}
	}
}

// ADR-0100: enabling and disabling a service bumps services_version in the
// same statement that writes the row, so "changed" and "to publish" are one
// atomic fact (an outbox with no extra table, like ADR-0090's state_version).

func TestServiceEnablementRepository_EveryEnableAndDisableBumpsTheServicesVersion(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	version := func() int64 {
		got, err := f.enablements.ListUnpublishedServices(ctx, 100)
		if err != nil || len(got) != 1 {
			t.Fatalf("ListUnpublishedServices = %+v, %v; want exactly the project", got, err)
		}
		return got[0].Version
	}

	// Act / Assert
	f.enable(t, id, "storage")
	if got := version(); got != 1 {
		t.Fatalf("after enabling storage = %d, want 1", got)
	}
	f.enable(t, id, "config")
	if got := version(); got != 2 {
		t.Fatalf("after enabling config = %d, want 2", got)
	}
	if err := f.enablements.Delete(ctx, id, "storage"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := version(); got != 3 {
		t.Fatalf("after disabling storage = %d, want 3", got)
	}
}

func TestServiceEnablementRepository_AFailedEnableDoesNotBumpTheVersion(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	f.enable(t, id, "storage")

	// Act: enabling an already-enabled service violates the primary key.
	_, err := f.enablements.Create(ctx, id, "storage", enabledBy)

	// Assert
	if err == nil {
		t.Fatal("Create succeeded for an already-enabled service")
	}
	got, _ := f.enablements.ListUnpublishedServices(ctx, 100)
	if len(got) != 1 || got[0].Version != 1 {
		t.Fatalf("ListUnpublishedServices = %+v, want version 1 (the failed enable must not count)", got)
	}
}

func TestServiceEnablementRepository_AFailedDeleteDoesNotBumpTheVersion(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	f.enable(t, id, "storage")

	// Act: "config" was never enabled.
	err := f.enablements.Delete(ctx, id, "config")

	// Assert
	if err == nil {
		t.Fatal("Delete succeeded for a service that was never enabled")
	}
	got, _ := f.enablements.ListUnpublishedServices(ctx, 100)
	if len(got) != 1 || got[0].Version != 1 {
		t.Fatalf("ListUnpublishedServices = %+v, want version 1", got)
	}
}

func TestServiceEnablementRepository_ListUnpublishedServicesReturnsTheWholeCurrentSetSorted(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	untouched := f.newProject(t, "untouched")
	changed := f.newProject(t, "changed")
	f.enable(t, changed, "storage", "config")

	// Act
	got, err := f.enablements.ListUnpublishedServices(ctx, 100)

	// Assert: the project that never enabled anything has nothing to publish.
	if err != nil {
		t.Fatalf("ListUnpublishedServices: %v", err)
	}
	if len(got) != 1 || got[0].ProjectID != changed {
		t.Fatalf("ListUnpublishedServices = %+v, want only %s (never-changed %s has nothing to publish)", got, changed, untouched)
	}
	if want := []string{"config", "storage"}; !reflect.DeepEqual(got[0].Services, want) {
		t.Fatalf("Services = %v, want %v", got[0].Services, want)
	}
}

func TestServiceEnablementRepository_DisablingTheLastServiceYieldsAnEmptySetNotNothing(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	f.enable(t, id, "storage")
	if err := f.enablements.MarkServicesPublished(ctx, id, 1); err != nil {
		t.Fatalf("MarkServicesPublished: %v", err)
	}

	// Act
	if err := f.enablements.Delete(ctx, id, "storage"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	got, err := f.enablements.ListUnpublishedServices(ctx, 100)

	// Assert: IAM must hear that nothing is enabled any more.
	if err != nil {
		t.Fatalf("ListUnpublishedServices: %v", err)
	}
	if len(got) != 1 || got[0].ProjectID != id || len(got[0].Services) != 0 || got[0].Version != 2 {
		t.Fatalf("ListUnpublishedServices = %+v, want the project with an empty set at version 2", got)
	}
}

func TestServiceEnablementRepository_MarkServicesPublishedRemovesItFromTheListOnlyIfTheVersionStillMatches(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	f.enable(t, id, "storage") // version 1

	// Act: version 1 is published, but a second service is enabled meanwhile.
	f.enable(t, id, "config") // version 2
	if err := f.enablements.MarkServicesPublished(ctx, id, 1); err != nil {
		t.Fatalf("MarkServicesPublished: %v", err)
	}
	stillListed, _ := f.enablements.ListUnpublishedServices(ctx, 100)
	if err := f.enablements.MarkServicesPublished(ctx, id, 2); err != nil {
		t.Fatalf("MarkServicesPublished: %v", err)
	}
	afterCatchingUp, _ := f.enablements.ListUnpublishedServices(ctx, 100)
	// A late acknowledgement of an older version must not re-queue the project.
	if err := f.enablements.MarkServicesPublished(ctx, id, 1); err != nil {
		t.Fatalf("MarkServicesPublished: %v", err)
	}
	afterLateAck, _ := f.enablements.ListUnpublishedServices(ctx, 100)

	// Assert
	if len(stillListed) != 1 || stillListed[0].Version != 2 {
		t.Fatalf("after publishing v1 while at v2: %+v, want the project still listed at version 2", stillListed)
	}
	if len(afterCatchingUp) != 0 {
		t.Fatalf("after publishing v2: %+v, want nothing", afterCatchingUp)
	}
	if len(afterLateAck) != 0 {
		t.Fatalf("after a late ack of v1: %+v, want nothing (published_version must never move backwards)", afterLateAck)
	}
}

func TestServiceEnablementRepository_ListUnpublishedServicesHonoursTheLimit(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	f.enable(t, f.newProject(t, "a"), "storage")
	f.enable(t, f.newProject(t, "b"), "storage")

	// Act
	got, err := f.enablements.ListUnpublishedServices(ctx, 1)

	// Assert
	if err != nil || len(got) != 1 {
		t.Fatalf("ListUnpublishedServices(limit 1) = %+v, %v; want one", got, err)
	}
}

func TestServiceEnablementRepository_ListServicesChangedIsTheReconciliationInput(t *testing.T) {
	// Arrange: published or not, every project whose enabled services ever
	// changed is republished by the periodic reconciliation (a message may be
	// lost in the broker). That includes a project whose last service was
	// disabled: IAM must hear that nothing is enabled any more.
	ctx := context.Background()
	f := newEnablementFixture(t)
	published := f.newProject(t, "published")
	f.enable(t, published, "storage")
	if err := f.enablements.MarkServicesPublished(ctx, published, 1); err != nil {
		t.Fatalf("MarkServicesPublished: %v", err)
	}
	f.enable(t, f.newProject(t, "unpublished"), "config")
	disabled := f.newProject(t, "disabled")
	f.enable(t, disabled, "storage")
	if err := f.enablements.Delete(ctx, disabled, "storage"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	f.newProject(t, "never-changed")

	// Act
	got, err := f.enablements.ListServicesChanged(ctx)

	// Assert
	if err != nil {
		t.Fatalf("ListServicesChanged: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ListServicesChanged = %+v, want published, unpublished and disabled", got)
	}
	for _, s := range got {
		if s.ProjectID == disabled && len(s.Services) != 0 {
			t.Errorf("disabled project snapshot %+v still lists services", s)
		}
	}
}

func TestServiceEnablementRepository_EnablingAnEnabledServiceReturnsErrAlreadyEnabled(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newEnablementFixture(t)
	id := f.newProject(t, "app")
	f.enable(t, id, "pubsub")

	// Act
	_, err := f.enablements.Create(ctx, id, "pubsub", enabledBy)

	// Assert
	if !errors.Is(err, projectrepo.ErrAlreadyEnabled) {
		t.Fatalf("err = %v, want ErrAlreadyEnabled", err)
	}
}
