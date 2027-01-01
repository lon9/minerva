package airepo_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/ai/dbtest"
	"github.com/lon9/minerva/db/airepo"
)

func newRunFixture(t *testing.T) (*airepo.RunRepository, *airepo.CredentialRepository, string) {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	creds := airepo.NewCredentialRepository(pool)
	c, err := creds.Create(context.Background(),
		newCredential(t, newKeyring(t, "k1"), airepo.ScopeOrganization, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	return airepo.NewRunRepository(pool), creds, c.ID
}

func newRun(credID string) airepo.Run {
	return airepo.Run{
		ProjectID:    uuid.New().String(),
		Feature:      "analyze_failure",
		OnBehalfOf:   "user-1",
		CredentialID: credID,
	}
}

func TestRunRepository_StartRecordsARunningRun(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, _, credID := newRunFixture(t)

	// Act
	started, err := r.Start(ctx, newRun(credID))

	// Assert
	require.NoError(t, err)
	require.NotEmpty(t, started.ID)
	got, err := r.Get(ctx, started.ID)
	require.NoError(t, err)
	require.Equal(t, airepo.RunRunning, got.Status)
	require.Equal(t, "user-1", got.OnBehalfOf)
	require.Equal(t, credID, got.CredentialID)
	require.Nil(t, got.FinishedAt)
	require.False(t, got.StartedAt.IsZero())
}

func TestRunRepository_FinishRecordsOutcomeAndTokens(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, _, credID := newRunFixture(t)
	started, err := r.Start(ctx, newRun(credID))
	require.NoError(t, err)
	at := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

	// Act
	err = r.Finish(ctx, started.ID, airepo.RunOutcome{
		Status: airepo.RunLimitExceeded, Steps: 4, InputTokens: 900, OutputTokens: 120, ErrorCode: "step_budget",
	}, at)

	// Assert
	require.NoError(t, err)
	got, err := r.Get(ctx, started.ID)
	require.NoError(t, err)
	require.Equal(t, airepo.RunLimitExceeded, got.Status)
	require.Equal(t, 4, got.Steps)
	require.EqualValues(t, 900, got.InputTokens)
	require.EqualValues(t, 120, got.OutputTokens)
	require.Equal(t, "step_budget", got.ErrorCode)
	require.NotNil(t, got.FinishedAt)
	require.True(t, got.FinishedAt.Equal(at))
}

func TestRunRepository_FinishRefusesToLeaveARunRunningOrFinishTwice(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, _, credID := newRunFixture(t)
	started, err := r.Start(ctx, newRun(credID))
	require.NoError(t, err)

	// Act
	errRunning := r.Finish(ctx, started.ID, airepo.RunOutcome{Status: airepo.RunRunning}, time.Now())
	require.NoError(t, r.Finish(ctx, started.ID, airepo.RunOutcome{Status: airepo.RunSucceeded}, time.Now()))
	errTwice := r.Finish(ctx, started.ID, airepo.RunOutcome{Status: airepo.RunFailed}, time.Now())

	// Assert
	require.ErrorIs(t, errRunning, airepo.ErrInvalid)
	require.ErrorIs(t, errTwice, airepo.ErrNotFound)
	got, err := r.Get(ctx, started.ID)
	require.NoError(t, err)
	require.Equal(t, airepo.RunSucceeded, got.Status)
}

func TestRunRepository_FinishOfUnknownRunIsNotFound(t *testing.T) {
	// Arrange
	r, _, _ := newRunFixture(t)

	// Act
	err := r.Finish(context.Background(), uuid.New().String(), airepo.RunOutcome{Status: airepo.RunSucceeded}, time.Now())

	// Assert
	require.ErrorIs(t, err, airepo.ErrNotFound)
}

func TestRunRepository_RunSurvivesCredentialDeletion(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, creds, credID := newRunFixture(t)
	started, err := r.Start(ctx, newRun(credID))
	require.NoError(t, err)

	// Act
	require.NoError(t, creds.Delete(ctx, credID))
	got, err := r.Get(ctx, started.ID)

	// Assert
	require.NoError(t, err)
	require.Empty(t, got.CredentialID)
}

func TestRunRepository_GetUnknownRunIsNotFound(t *testing.T) {
	// Arrange
	r, _, _ := newRunFixture(t)

	// Act
	_, err := r.Get(context.Background(), uuid.New().String())

	// Assert
	require.ErrorIs(t, err, airepo.ErrNotFound)
}
