package meteringrepo_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/metering/dbtest"
	"github.com/lon9/minerva/db/meteringrepo"
)

var hour0 = time.Date(2026, 10, 22, 3, 0, 0, 0, time.UTC)

func hourlyRow(periodStart time.Time, quantity string) meteringrepo.HourlyRow {
	q := decimal.RequireFromString(quantity)
	return meteringrepo.HourlyRow{
		ProjectID: "proj-1", ClusterID: "cluster-a", Service: "application", Meter: "compute_cpu",
		PeriodStart: periodStart, OrganizationID: "org-1", Quantity: &q, Unit: "core_seconds",
		Complete: true, CollectedAt: periodStart.Add(time.Hour + 5*time.Minute),
	}
}

func newHourlyRepo(t *testing.T) *meteringrepo.HourlyRepository {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	r := meteringrepo.NewHourlyRepository(pool)
	require.NoError(t, r.EnsurePartitions(context.Background(), hour0, hour0))
	return r
}

func TestHourlyRepository_UpsertWritesTheRowAndRereadsItExactly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newHourlyRepo(t)
	row := hourlyRow(hour0, "123456789012345678.5")

	// Act
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{row}))
	got, err := r.List(ctx, "proj-1", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.True(t, row.Quantity.Equal(*got[0].Quantity), "numeric must not lose precision")
	require.Equal(t, "org-1", got[0].OrganizationID)
	require.True(t, got[0].Complete)
	require.Nil(t, got[0].ClosedAt)
}

func TestHourlyRepository_UpsertIsIdempotentForTheSamePrimaryKey(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newHourlyRepo(t)
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "10")}))

	// Act
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "10")}))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "12")}))
	got, err := r.List(ctx, "proj-1", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1, "the same key must not produce a second row")
	require.True(t, decimal.RequireFromString("12").Equal(*got[0].Quantity), "a re-collection inside the window overwrites")
}

func TestHourlyRepository_UpsertStoresAMissingHourAsNullAndIncomplete(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newHourlyRepo(t)
	row := hourlyRow(hour0, "0")
	row.Quantity = nil
	row.Complete = false

	// Act
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{row}))
	got, err := r.List(ctx, "proj-1", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Nil(t, got[0].Quantity, "a missing hour is NULL, never 0")
	require.False(t, got[0].Complete)
}

func TestHourlyRepository_ClosedRowsAreImmutable(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newHourlyRepo(t)
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "10")}))
	closed, err := r.CloseBefore(ctx, hour0.Add(time.Hour), hour0.Add(4*time.Hour))
	require.NoError(t, err)
	require.Equal(t, int64(1), closed)

	// Act
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "99")}))
	got, err := r.List(ctx, "proj-1", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.True(t, decimal.RequireFromString("10").Equal(*got[0].Quantity), "a closed hour must not change")
	require.NotNil(t, got[0].ClosedAt)
}

func TestHourlyRepository_ListOnlyReturnsTheRequestedProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newHourlyRepo(t)
	other := hourlyRow(hour0, "5")
	other.ProjectID = "proj-2"
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "10"), other}))

	// Act
	got, err := r.List(ctx, "proj-1", hour0, hour0.Add(time.Hour))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "proj-1", got[0].ProjectID)
}

func TestHourlyRepository_EnsurePartitionsIsIdempotentAndCoversTheRange(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	r := meteringrepo.NewHourlyRepository(pool)
	from := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	// Act
	require.NoError(t, r.EnsurePartitions(ctx, from, to))
	require.NoError(t, r.EnsurePartitions(ctx, from, to))
	var count int
	err := pool.QueryRow(ctx,
		`SELECT count(*) FROM pg_inherits WHERE inhparent = 'usage_hourly'::regclass`).Scan(&count)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 3, count, "october, november and december")
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{
		hourlyRow(time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC), "1"),
		hourlyRow(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "1"),
	}))
}

func TestHourlyRepository_UpsertFailsWhenNoPartitionCoversTheHour(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewHourlyRepository(dbtest.NewPostgres(t))

	// Act
	err := r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "1")})

	// Assert
	require.Error(t, err, "rows must never be silently dropped or put in a default partition")
}

func TestHourlyRepository_DropPartitionsBeforeDropsOnlyWholeOldMonths(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	r := meteringrepo.NewHourlyRepository(pool)
	require.NoError(t, r.EnsurePartitions(ctx,
		time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{
		hourlyRow(time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC), "1"),
		hourlyRow(time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC), "1"),
	}))
	_, err0 := meteringrepo.NewDailyRepository(pool).RollupDay(ctx, time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err0)

	// Act: the cutoff is mid-September, so only August is entirely older
	dropped, err := r.DropPartitionsBefore(ctx, time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC))
	got, listErr := r.List(ctx, "proj-1", time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))

	// Assert
	require.NoError(t, err)
	require.NoError(t, listErr)
	require.Equal(t, 1, dropped)
	require.Len(t, got, 1)
	require.Equal(t, 9, int(got[0].PeriodStart.Month()))
}

func TestHourlyRepository_ListPeriodReturnsOnlyTheRequestedMetersOfThatHourAcrossProjects(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := newHourlyRepo(t)
	other := hourlyRow(hour0, "5")
	other.ProjectID = "proj-2"
	memory := hourlyRow(hour0, "7")
	memory.Meter = "compute_memory"
	objects := hourlyRow(hour0, "9")
	objects.Meter = "object_storage"
	nextHour := hourlyRow(hour0.Add(time.Hour), "11")
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(hour0, "1"), other, memory, objects, nextHour}))

	// Act
	got, err := r.ListPeriod(ctx, hour0, []string{"compute_cpu", "compute_memory"})

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, "proj-1", got[0].ProjectID)
	require.Equal(t, "proj-2", got[2].ProjectID)
}

func TestHourlyRepository_DropPartitionsBeforeKeepsAMonthWhoseDailyRollupIsNotDone(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	hourly := meteringrepo.NewHourlyRepository(pool)
	daily := meteringrepo.NewDailyRepository(pool)
	require.NoError(t, hourly.EnsurePartitions(ctx,
		time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)))
	day1 := time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 8, 6, 0, 0, 0, 0, time.UTC)
	require.NoError(t, hourly.Upsert(ctx, []meteringrepo.HourlyRow{hourlyRow(day1, "1"), hourlyRow(day2, "1")}))
	_, err := daily.RollupDay(ctx, day1) // 8/6 is not rolled up
	require.NoError(t, err)
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	// Act
	dropped, err := hourly.DropPartitionsBefore(ctx, cutoff)
	require.NoError(t, err)
	_, rollErr := daily.RollupDay(ctx, day2)
	require.NoError(t, rollErr)
	droppedAfter, errAfter := hourly.DropPartitionsBefore(ctx, cutoff)

	// Assert
	require.Equal(t, 0, dropped, "hourly data without a daily row must never be dropped")
	require.NoError(t, errAfter)
	require.Equal(t, 1, droppedAfter)
}

func TestHourlyRepository_UpsertWritesManyRowsInOneCall(t *testing.T) {
	// Arrange: one hour of a large fleet, one row per project.
	ctx := context.Background()
	r := newHourlyRepo(t)
	const projects = 500
	rows := make([]meteringrepo.HourlyRow, 0, projects)
	for i := 0; i < projects; i++ {
		row := hourlyRow(hour0, "7")
		row.ProjectID = fmt.Sprintf("proj-%04d", i)
		rows = append(rows, row)
	}

	// Act
	require.NoError(t, r.Upsert(ctx, rows))
	got, err := r.ListPeriod(ctx, hour0, []string{"compute_cpu"})

	// Assert
	require.NoError(t, err)
	require.Len(t, got, projects)
}

func TestHourlyRepository_UpsertWritesNothingWhenOneRowFails(t *testing.T) {
	// Arrange: the second row falls in a month with no partition.
	ctx := context.Background()
	r := newHourlyRepo(t)
	good := hourlyRow(hour0, "7")
	bad := hourlyRow(hour0.AddDate(0, 3, 0), "7")

	// Act
	err := r.Upsert(ctx, []meteringrepo.HourlyRow{good, bad})
	got, listErr := r.List(ctx, "proj-1", hour0, hour0.Add(time.Hour))

	// Assert
	require.Error(t, err)
	require.NoError(t, listErr)
	require.Empty(t, got, "the batch is atomic")
}
