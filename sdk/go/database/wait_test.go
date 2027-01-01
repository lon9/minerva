package database_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/database"
	"github.com/lon9/minerva/sdk/go/status"
)

func dbWithPhase(p commonv1.ResourcePhase, reason string) *databasev1.Database {
	return &databasev1.Database{DatabaseId: "db-1", Status: &databasev1.DatabaseStatus{Phase: p, Reason: reason}}
}

func TestWaitDatabase_ReturnsOnceTheDatabaseIsAvailable(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	phases := []commonv1.ResourcePhase{
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	}
	client := newTestClient(t, &mockServer{get: func(*databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
		return dbWithPhase(phases[int(calls.Add(1))-1], "Provisioning"), nil
	}})

	// Act
	db, err := client.WaitDatabase(context.Background(), "p", "e", "db-1", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitDatabase: %v", err)
	}
	if !status.Available(database.ResourceStatus(db)) || calls.Load() != 3 {
		t.Errorf("phase=%v calls=%d, want AVAILABLE after 3 reads", db.GetStatus().GetPhase(), calls.Load())
	}
}

func TestWaitDatabase_ReturnsAFailedDatabaseWithoutAnError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{get: func(*databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
		return dbWithPhase(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "ClusterUnrecoverable"), nil
	}})

	// Act
	db, err := client.WaitDatabase(context.Background(), "p", "e", "db-1", time.Millisecond)

	// Assert
	if err != nil || !status.Failed(database.ResourceStatus(db)) {
		t.Errorf("phase=%v err=%v", db.GetStatus().GetPhase(), err)
	}
}

func TestWaitDatabase_StopsWhenTheContextEnds(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{get: func(*databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
		return dbWithPhase(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Provisioning"), nil
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	// Act
	_, err := client.WaitDatabase(ctx, "p", "e", "db-1", 5*time.Millisecond)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestResourceStatus_CarriesPhaseReasonAndMessage(t *testing.T) {
	// Arrange
	db := &databasev1.Database{Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "R", Message: "m"}}

	// Act
	got := database.ResourceStatus(db)

	// Assert
	if got.GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_FAILED || got.GetReason() != "R" || got.GetMessage() != "m" {
		t.Errorf("got %v", got)
	}
}
