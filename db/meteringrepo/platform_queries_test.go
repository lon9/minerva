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

var platformDay = time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)

func dailyRow(project, org, meter string, dayOffset int, q string, incompleteHours int) meteringrepo.DailyRow {
	row := meteringrepo.DailyRow{
		ProjectID: project, ClusterID: "c1", Service: "application", Meter: meter,
		PeriodDay: platformDay.AddDate(0, 0, dayOffset), OrganizationID: org, Unit: "core_seconds",
		Complete: incompleteHours == 0, IncompleteHours: incompleteHours,
	}
	if q != "" {
		d := decimal.RequireFromString(q)
		row.Quantity = &d
	}
	return row
}

func TestDailyRepository_OrganizationTotalsSumsPerProjectAndMeterWithinTheOrganizationOnly(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewDailyRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.DailyRow{
		dailyRow("p1", "org-1", "compute_cpu", 0, "10", 0),
		dailyRow("p1", "org-1", "compute_cpu", 1, "5", 3),
		dailyRow("p1", "org-1", "compute_cpu", 2, "100", 0), // outside [from, to)
		dailyRow("p2", "org-1", "compute_cpu", 0, "7", 0),
		dailyRow("p2", "org-1", "compute_memory", 0, "", 24), // nothing complete
		dailyRow("p3", "org-2", "compute_cpu", 0, "999", 0),  // another organization
	}))

	// Act
	got, err := r.OrganizationTotals(ctx, "org-1", platformDay, platformDay.AddDate(0, 0, 2), nil)

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, "p1", got[0].ProjectID)
	require.True(t, decimal.RequireFromString("15").Equal(*got[0].Quantity))
	require.Equal(t, 3, got[0].IncompleteHours)
	require.Equal(t, "p2", got[1].ProjectID)
	require.Equal(t, "compute_cpu", got[1].Meter)
	require.Equal(t, "p2", got[2].ProjectID)
	require.Equal(t, "compute_memory", got[2].Meter)
	require.Nil(t, got[2].Quantity, "a meter with no complete day has no quantity, not 0")
	require.Equal(t, 24, got[2].IncompleteHours)
}

func TestDailyRepository_OrganizationTotalsNarrowsToTheRequestedMeters(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewDailyRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.DailyRow{
		dailyRow("p1", "org-1", "compute_cpu", 0, "10", 0),
		dailyRow("p1", "org-1", "compute_memory", 0, "20", 0),
	}))

	// Act
	got, err := r.OrganizationTotals(ctx, "org-1", platformDay, platformDay.AddDate(0, 0, 1), []string{"compute_memory"})

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "compute_memory", got[0].Meter)
}

func TestDailyRepository_TopProjectsOrdersByQuantityDescendingAndPages(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewDailyRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.DailyRow{
		dailyRow("p1", "org-1", "compute_cpu", 0, "10", 0),
		dailyRow("p2", "org-2", "compute_cpu", 0, "30", 0),
		dailyRow("p2", "org-2", "compute_cpu", 1, "10", 0),
		dailyRow("p3", "org-1", "compute_cpu", 0, "", 24),
		dailyRow("p4", "org-1", "compute_cpu", 0, "10", 0),
		dailyRow("p5", "org-1", "compute_memory", 0, "1000", 0), // another meter
	}))
	to := platformDay.AddDate(0, 0, 2)

	// Act
	first, err := r.TopProjects(ctx, "compute_cpu", platformDay, to, 2, 0)
	rest, errRest := r.TopProjects(ctx, "compute_cpu", platformDay, to, 2, 2)

	// Assert
	require.NoError(t, err)
	require.NoError(t, errRest)
	require.Len(t, first, 2)
	require.Equal(t, "p2", first[0].ProjectID)
	require.Equal(t, "org-2", first[0].OrganizationID)
	require.True(t, decimal.RequireFromString("40").Equal(*first[0].Quantity))
	require.Equal(t, "p1", first[1].ProjectID, "ties break by project id")
	require.Len(t, rest, 2)
	require.Equal(t, "p4", rest[0].ProjectID)
	require.Equal(t, "p3", rest[1].ProjectID, "projects with no quantity come last")
	require.Nil(t, rest[1].Quantity)
}

func TestDailyRepository_ExportPagesByPrimaryKeyAndFiltersByOrganizationAndProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewDailyRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Upsert(ctx, []meteringrepo.DailyRow{
		dailyRow("p1", "org-1", "compute_cpu", 0, "1", 0),
		dailyRow("p1", "org-1", "compute_cpu", 1, "2", 0),
		dailyRow("p2", "org-1", "compute_cpu", 0, "3", 0),
		dailyRow("p3", "org-2", "compute_cpu", 0, "4", 0),
	}))
	filter := meteringrepo.ExportFilter{From: platformDay, To: platformDay.AddDate(0, 0, 2), OrganizationID: "org-1"}

	// Act
	page1, err := r.Export(ctx, filter, nil, 2)
	require.NoError(t, err)
	last := page1[len(page1)-1].Key()
	page2, err2 := r.Export(ctx, filter, &last, 2)
	onlyP2, err3 := r.Export(ctx, meteringrepo.ExportFilter{From: filter.From, To: filter.To, ProjectID: "p2"}, nil, 10)

	// Assert
	require.NoError(t, err2)
	require.NoError(t, err3)
	require.Len(t, page1, 2)
	require.Equal(t, "p1", page1[0].ProjectID)
	require.True(t, page1[0].Period.Equal(platformDay))
	require.True(t, page1[1].Period.Equal(platformDay.AddDate(0, 0, 1)))
	require.Len(t, page2, 1)
	require.Equal(t, "p2", page2[0].ProjectID, "org-2's p3 never appears")
	require.Len(t, onlyP2, 1)
}

func TestHourlyRepository_ExportReadsHourlyRowsAsExportRows(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewHourlyRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.EnsurePartitions(ctx, platformDay, platformDay.AddDate(0, 1, 0)))
	missing := hourlyRow(platformDay.Add(time.Hour), "0")
	missing.Quantity, missing.Complete = nil, false
	require.NoError(t, r.Upsert(ctx, []meteringrepo.HourlyRow{
		hourlyRow(platformDay, "5"), missing, hourlyRow(platformDay.Add(48*time.Hour), "9"),
	}))
	filter := meteringrepo.ExportFilter{From: platformDay, To: platformDay.Add(24 * time.Hour)}

	// Act
	got, err := r.Export(ctx, filter, nil, 10)

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.True(t, decimal.RequireFromString("5").Equal(*got[0].Quantity))
	require.Nil(t, got[1].Quantity)
	require.False(t, got[1].Complete)
}

func TestCollectorRunRepository_ListSinceReturnsRunsFromThatPeriodOn(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewCollectorRunRepository(dbtest.NewPostgres(t))
	now := platformDay.Add(10 * time.Hour)
	require.NoError(t, r.Record(ctx, "compute", platformDay.Add(-48*time.Hour), meteringrepo.RunOK, "", now))
	require.NoError(t, r.Record(ctx, "compute", platformDay, meteringrepo.RunFailed, "boom", now))
	require.NoError(t, r.Record(ctx, "build", platformDay, meteringrepo.RunOK, "", now))

	// Act
	got, err := r.ListSince(ctx, platformDay)

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "build", got[0].Source, "ordered by source then period")
	require.Equal(t, "compute", got[1].Source)
	require.Equal(t, "boom", got[1].LastError)
}
