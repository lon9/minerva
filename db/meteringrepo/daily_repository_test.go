package meteringrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/metering/dbtest"
	"github.com/lon9/minerva/db/meteringrepo"
)

func TestDailyRepository_UpsertIsIdempotentAndRoundTripsIncompleteDays(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewDailyRepository(dbtest.NewPostgres(t))
	day := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	q := decimal.RequireFromString("86400")
	row := meteringrepo.DailyRow{
		ProjectID: "proj-1", ClusterID: "cluster-a", Service: "application", Meter: "compute_cpu",
		PeriodDay: day, OrganizationID: "org-1", Quantity: &q, Unit: "core_seconds",
		Complete: false, IncompleteHours: 2,
	}

	// Act
	require.NoError(t, r.Upsert(ctx, []meteringrepo.DailyRow{row}))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.DailyRow{row}))
	got, err := r.List(ctx, "proj-1", day, day.AddDate(0, 0, 1))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.False(t, got[0].Complete)
	require.Equal(t, 2, got[0].IncompleteHours)
	require.True(t, q.Equal(*got[0].Quantity))
}

func TestDailyRepository_RollupDaySumsCompleteHoursAndCountsMissingOnes(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	hourly := meteringrepo.NewHourlyRepository(pool)
	daily := meteringrepo.NewDailyRepository(pool)
	day := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	require.NoError(t, hourly.EnsurePartitions(ctx, day, day.AddDate(0, 1, 0)))
	row := func(h int, q string, complete bool) meteringrepo.HourlyRow {
		if !complete {
			q = "0"
		}
		r := hourlyRow(day.Add(time.Duration(h)*time.Hour), q)
		if !complete {
			r.Quantity, r.Complete = nil, false
		}
		return r
	}
	otherDay := hourlyRow(day.Add(24*time.Hour), "1000") // must not leak into the 21st
	rows := []meteringrepo.HourlyRow{row(0, "10", true), row(1, "20", true), row(2, "", false), otherDay}
	for h := range 24 {
		m := hourlyRow(day.Add(time.Duration(h)*time.Hour), "5")
		m.Meter = "compute_memory"
		rows = append(rows, m)
	}
	require.NoError(t, hourly.Upsert(ctx, rows))

	// Act
	n, err := daily.RollupDay(ctx, day)
	require.NoError(t, err)
	again, errAgain := daily.RollupDay(ctx, day)
	got, listErr := daily.List(ctx, "proj-1", day, day.AddDate(0, 0, 1))

	// Assert
	require.NoError(t, err)
	require.NoError(t, errAgain)
	require.NoError(t, listErr)
	require.Equal(t, int64(2), n)
	require.Equal(t, int64(2), again, "rollup is idempotent")
	require.Len(t, got, 2)
	cpu, mem := got[0], got[1] // ordered by service, meter
	require.Equal(t, "compute_cpu", cpu.Meter)
	require.False(t, cpu.Complete)
	require.Equal(t, 1, cpu.IncompleteHours)
	require.True(t, decimal.RequireFromString("30").Equal(*cpu.Quantity), "sum of the complete hours only")
	require.Equal(t, "compute_memory", mem.Meter)
	require.True(t, mem.Complete)
	require.Equal(t, 0, mem.IncompleteHours)
	require.True(t, decimal.RequireFromString("120").Equal(*mem.Quantity))
}

func TestDailyRepository_RollupDayOfAnAllMissingSeriesHasNoQuantityNotZero(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	hourly := meteringrepo.NewHourlyRepository(pool)
	daily := meteringrepo.NewDailyRepository(pool)
	day := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	require.NoError(t, hourly.EnsurePartitions(ctx, day, day))
	gap := hourlyRow(day, "0")
	gap.Quantity, gap.Complete, gap.OrganizationID = nil, false, "unknown"
	require.NoError(t, hourly.Upsert(ctx, []meteringrepo.HourlyRow{gap}))

	// Act
	_, err := daily.RollupDay(ctx, day)
	got, listErr := daily.List(ctx, "proj-1", day, day.AddDate(0, 0, 1))

	// Assert
	require.NoError(t, err)
	require.NoError(t, listErr)
	require.Len(t, got, 1)
	require.Nil(t, got[0].Quantity)
	require.False(t, got[0].Complete)
	require.Equal(t, 1, got[0].IncompleteHours)
}
