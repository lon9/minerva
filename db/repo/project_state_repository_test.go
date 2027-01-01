package repo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

const stateProjectID = "11111111-1111-1111-1111-111111111111"

func TestProjectStateRepository_GetReturnsNotFoundForAnUnknownProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	states := repo.NewProjectStateRepository(dbtest.NewPostgres(t))

	// Act
	_, err := states.Get(ctx, stateProjectID)

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("Get err = %v, want ErrNotFound", err)
	}
}

func TestProjectStateRepository_ApplyStoresTheStateAndGetReadsItBack(t *testing.T) {
	// Arrange
	ctx := context.Background()
	states := repo.NewProjectStateRepository(dbtest.NewPostgres(t))

	// Act
	if err := states.Apply(ctx, stateProjectID, "DELETE_REQUESTED", 1); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	got, err := states.Get(ctx, stateProjectID)

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.State != "DELETE_REQUESTED" || got.Version != 1 {
		t.Fatalf("got %+v, want DELETE_REQUESTED v1", got)
	}
}

func TestProjectStateRepository_ApplyIgnoresAnOlderVersion(t *testing.T) {
	// Arrange: v3 already stored; a delayed v2 arrives.
	ctx := context.Background()
	states := repo.NewProjectStateRepository(dbtest.NewPostgres(t))
	if err := states.Apply(ctx, stateProjectID, "DELETING", 3); err != nil {
		t.Fatalf("Apply v3: %v", err)
	}

	// Act
	if err := states.Apply(ctx, stateProjectID, "DELETE_REQUESTED", 2); err != nil {
		t.Fatalf("Apply v2: %v", err)
	}

	// Assert
	got, _ := states.Get(ctx, stateProjectID)
	if got.State != "DELETING" || got.Version != 3 {
		t.Fatalf("got %+v, want DELETING v3 (an older version must not overwrite)", got)
	}
}

func TestProjectStateRepository_ApplyOfTheSameVersionIsIdempotent(t *testing.T) {
	ctx := context.Background()
	states := repo.NewProjectStateRepository(dbtest.NewPostgres(t))

	for i := range 2 {
		if err := states.Apply(ctx, stateProjectID, "DELETING", 3); err != nil {
			t.Fatalf("Apply #%d: %v", i, err)
		}
	}

	got, _ := states.Get(ctx, stateProjectID)
	if got.State != "DELETING" || got.Version != 3 {
		t.Fatalf("got %+v, want DELETING v3", got)
	}
}

func TestProjectStateRepository_ApplyAdvancesToANewerVersion(t *testing.T) {
	ctx := context.Background()
	states := repo.NewProjectStateRepository(dbtest.NewPostgres(t))
	_ = states.Apply(ctx, stateProjectID, "DELETE_REQUESTED", 1)

	if err := states.Apply(ctx, stateProjectID, "ACTIVE", 2); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	got, _ := states.Get(ctx, stateProjectID)
	if got.State != "ACTIVE" || got.Version != 2 {
		t.Fatalf("got %+v, want ACTIVE v2", got)
	}
}

func TestProjectStateRepository_ApplyRejectsAnUnknownState(t *testing.T) {
	ctx := context.Background()
	states := repo.NewProjectStateRepository(dbtest.NewPostgres(t))

	if err := states.Apply(ctx, stateProjectID, "BOGUS", 1); err == nil {
		t.Fatal("Apply accepted an unknown state")
	}
}
