package repo_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
)

const enablementProjectID = "22222222-2222-2222-2222-222222222222"

func TestProjectServiceEnablementRepository_GetEnabledReturnsNothingForAnUnknownProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	enablements := repo.NewProjectServiceEnablementRepository(dbtest.NewPostgres(t))

	// Act
	got, err := enablements.GetEnabled(ctx, enablementProjectID)

	// Assert: a Project IAM has never heard of has enabled no OPT_IN service.
	if err != nil {
		t.Fatalf("GetEnabled: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("GetEnabled = %v, want none", got)
	}
}

func TestProjectServiceEnablementRepository_ApplyStoresTheSetAndGetEnabledReadsItBack(t *testing.T) {
	// Arrange
	ctx := context.Background()
	enablements := repo.NewProjectServiceEnablementRepository(dbtest.NewPostgres(t))

	// Act
	if err := enablements.Apply(ctx, enablementProjectID, []string{"storage", "config"}, 1); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	got, err := enablements.GetEnabled(ctx, enablementProjectID)

	// Assert
	if err != nil {
		t.Fatalf("GetEnabled: %v", err)
	}
	if want := []string{"config", "storage"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("GetEnabled = %v, want %v (sorted)", got, want)
	}
}

func TestProjectServiceEnablementRepository_ApplyIgnoresAnOlderVersion(t *testing.T) {
	// Arrange: v3 already stored; a delayed v2 arrives.
	ctx := context.Background()
	enablements := repo.NewProjectServiceEnablementRepository(dbtest.NewPostgres(t))
	if err := enablements.Apply(ctx, enablementProjectID, []string{"storage"}, 3); err != nil {
		t.Fatalf("Apply v3: %v", err)
	}

	// Act
	if err := enablements.Apply(ctx, enablementProjectID, []string{"config"}, 2); err != nil {
		t.Fatalf("Apply v2: %v", err)
	}
	got, err := enablements.GetEnabled(ctx, enablementProjectID)

	// Assert
	if err != nil {
		t.Fatalf("GetEnabled: %v", err)
	}
	if want := []string{"storage"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("GetEnabled = %v, want %v (the older v2 must be ignored)", got, want)
	}
}

func TestProjectServiceEnablementRepository_ApplyAnEmptySetDisablesEverything(t *testing.T) {
	// Arrange
	ctx := context.Background()
	enablements := repo.NewProjectServiceEnablementRepository(dbtest.NewPostgres(t))
	if err := enablements.Apply(ctx, enablementProjectID, []string{"storage"}, 1); err != nil {
		t.Fatalf("Apply v1: %v", err)
	}

	// Act
	if err := enablements.Apply(ctx, enablementProjectID, nil, 2); err != nil {
		t.Fatalf("Apply v2: %v", err)
	}
	got, err := enablements.GetEnabled(ctx, enablementProjectID)

	// Assert
	if err != nil {
		t.Fatalf("GetEnabled: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("GetEnabled = %v, want none", got)
	}
}
