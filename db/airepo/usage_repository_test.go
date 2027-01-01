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

func newUsageFixture(t *testing.T) (*airepo.UsageRepository, string) {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	creds := airepo.NewCredentialRepository(pool)
	c, err := creds.Create(context.Background(),
		newCredential(t, newKeyring(t, "k1"), airepo.ScopeOrganization, uuid.New().String(), airepo.ProviderAnthropic, ""))
	require.NoError(t, err)
	return airepo.NewUsageRepository(pool), c.ID
}

func TestUsageRepository_AddAccumulatesIntoTheSameDayRow(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, credID := newUsageFixture(t)
	project := uuid.New().String()
	day := time.Date(2026, 10, 31, 23, 59, 0, 0, time.UTC)
	key := airepo.UsageKey{CredentialID: credID, ProjectID: project, Feature: "analyze_failure"}

	// Act
	require.NoError(t, r.Add(ctx, key, day, airepo.UsageDelta{InputTokens: 100, OutputTokens: 20, Requests: 1}))
	require.NoError(t, r.Add(ctx, key, day, airepo.UsageDelta{InputTokens: 50, OutputTokens: 5, Requests: 1}))
	total, err := r.DayTokens(ctx, credID, day)

	// Assert
	require.NoError(t, err)
	require.EqualValues(t, 175, total)
	rows, err := r.ListByProject(ctx, project, day, day)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.EqualValues(t, 150, rows[0].InputTokens)
	require.EqualValues(t, 25, rows[0].OutputTokens)
	require.EqualValues(t, 2, rows[0].Requests)
}

func TestUsageRepository_DayTokensSumsProjectsAndFeaturesOfOneCredentialOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, credID := newUsageFixture(t)
	day := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	p1, p2 := uuid.New().String(), uuid.New().String()
	require.NoError(t, r.Add(ctx, airepo.UsageKey{CredentialID: credID, ProjectID: p1, Feature: "a"}, day, airepo.UsageDelta{InputTokens: 10}))
	require.NoError(t, r.Add(ctx, airepo.UsageKey{CredentialID: credID, ProjectID: p1, Feature: "b"}, day, airepo.UsageDelta{OutputTokens: 5}))
	require.NoError(t, r.Add(ctx, airepo.UsageKey{CredentialID: credID, ProjectID: p2, Feature: "a"}, day, airepo.UsageDelta{InputTokens: 7}))

	// Act
	total, err := r.DayTokens(ctx, credID, day)
	other, errOther := r.DayTokens(ctx, uuid.New().String(), day)

	// Assert
	require.NoError(t, err)
	require.EqualValues(t, 22, total)
	require.NoError(t, errOther)
	require.EqualValues(t, 0, other)
}

func TestUsageRepository_DaysAreSeparatedInUTC(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, credID := newUsageFixture(t)
	jst := time.FixedZone("JST", 9*3600)
	// 2026-11-01 08:00 JST is still 2026-10-31 in UTC.
	lateJST := time.Date(2026, 11, 1, 8, 0, 0, 0, jst)
	key := airepo.UsageKey{CredentialID: credID, ProjectID: uuid.New().String(), Feature: "a"}
	require.NoError(t, r.Add(ctx, key, lateJST, airepo.UsageDelta{InputTokens: 9}))

	// Act
	utcDay, err := r.DayTokens(ctx, credID, time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC))
	nextDay, errNext := r.DayTokens(ctx, credID, time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))

	// Assert
	require.NoError(t, err)
	require.EqualValues(t, 9, utcDay)
	require.NoError(t, errNext)
	require.EqualValues(t, 0, nextDay)
}

func TestUsageRepository_AddRejectsNegativeDeltasAndLeavesTheRowUntouched(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, credID := newUsageFixture(t)
	day := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	key := airepo.UsageKey{CredentialID: credID, ProjectID: uuid.New().String(), Feature: "a"}
	require.NoError(t, r.Add(ctx, key, day, airepo.UsageDelta{InputTokens: 10}))

	// Act
	err := r.Add(ctx, key, day, airepo.UsageDelta{InputTokens: -5})
	total, errTotal := r.DayTokens(ctx, credID, day)

	// Assert
	require.Error(t, err)
	require.NoError(t, errTotal)
	require.EqualValues(t, 10, total)
}

func TestUsageRepository_ListByProjectFiltersByProjectAndRange(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r, credID := newUsageFixture(t)
	mine, other := uuid.New().String(), uuid.New().String()
	d1 := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	d3 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, d := range []time.Time{d1, d2, d3} {
		require.NoError(t, r.Add(ctx, airepo.UsageKey{CredentialID: credID, ProjectID: mine, Feature: "a"}, d, airepo.UsageDelta{InputTokens: 1}))
	}
	require.NoError(t, r.Add(ctx, airepo.UsageKey{CredentialID: credID, ProjectID: other, Feature: "a"}, d2, airepo.UsageDelta{InputTokens: 1}))

	// Act
	rows, err := r.ListByProject(ctx, mine, d2, d3)

	// Assert
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, d2, rows[0].Date)
	require.Equal(t, d3, rows[1].Date)
}
