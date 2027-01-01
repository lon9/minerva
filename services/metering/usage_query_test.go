package metering_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/meteringrepo"
	"github.com/lon9/minerva/services/metering"
)

type fakeHourly struct {
	rows []meteringrepo.HourlyRow
	err  error
	// got records the last List call.
	gotProject     string
	gotFrom, gotTo time.Time
	calls          int
}

func (f *fakeHourly) List(_ context.Context, projectID string, from, to time.Time) ([]meteringrepo.HourlyRow, error) {
	f.calls++
	f.gotProject, f.gotFrom, f.gotTo = projectID, from, to
	if f.err != nil {
		return nil, f.err
	}
	var out []meteringrepo.HourlyRow
	for _, r := range f.rows {
		if !r.PeriodStart.Before(from) && r.PeriodStart.Before(to) {
			out = append(out, r)
		}
	}
	return out, nil
}

type fakeDaily struct {
	rows       []meteringrepo.DailyRow
	err        error
	gotProject string
}

func (f *fakeDaily) List(_ context.Context, projectID string, from, to time.Time) ([]meteringrepo.DailyRow, error) {
	f.gotProject = projectID
	if f.err != nil {
		return nil, f.err
	}
	var out []meteringrepo.DailyRow
	for _, r := range f.rows {
		if !r.PeriodDay.Before(from) && r.PeriodDay.Before(to) {
			out = append(out, r)
		}
	}
	return out, nil
}

func dec(s string) *decimal.Decimal {
	d := decimal.RequireFromString(s)
	return &d
}

func utc(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }

func hour(meter, service, cluster string, at time.Time, q *decimal.Decimal) meteringrepo.HourlyRow {
	return meteringrepo.HourlyRow{
		ProjectID: testProject, ClusterID: cluster, Service: service, Meter: meter,
		PeriodStart: at, Quantity: q, Unit: "core_seconds", Complete: q != nil,
	}
}

func day(meter, service string, at time.Time, q *decimal.Decimal, incomplete int) meteringrepo.DailyRow {
	return meteringrepo.DailyRow{
		ProjectID: testProject, ClusterID: "c1", Service: service, Meter: meter,
		PeriodDay: at, Quantity: q, Unit: "core_seconds", Complete: incomplete == 0, IncompleteHours: incomplete,
	}
}

func newUsage(h *fakeHourly, d *fakeDaily) *metering.UsageService {
	return metering.NewUsageService(h, d)
}

func TestUsageService_GetProjectUsage_RejectsInvalidQueries(t *testing.T) {
	base := metering.UsageQuery{
		ProjectID: testProject, Start: utc(2026, 10, 1, 0), End: utc(2026, 10, 2, 0),
		Granularity: metering.GranularityHour,
	}
	cases := map[string]func(*metering.UsageQuery){
		"end is not after start": func(q *metering.UsageQuery) { q.End = q.Start },
		"granularity is missing": func(q *metering.UsageQuery) { q.Granularity = 0 },
		"hour span over 7 days":  func(q *metering.UsageQuery) { q.End = q.Start.Add(7*24*time.Hour + time.Second) },
		"day span over 400 days": func(q *metering.UsageQuery) {
			q.Granularity = metering.GranularityDay
			q.End = q.Start.AddDate(0, 0, 401)
		},
		"month span over 732 days": func(q *metering.UsageQuery) {
			q.Granularity = metering.GranularityMonth
			q.End = q.Start.AddDate(0, 0, 733)
		},
		"unknown meter":         func(q *metering.UsageQuery) { q.Meters = []string{"compute_gpu"} },
		"project id is missing": func(q *metering.UsageQuery) { q.ProjectID = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			hourly, daily := &fakeHourly{}, &fakeDaily{}
			q := base
			mutate(&q)

			// Act
			_, err := newUsage(hourly, daily).GetProjectUsage(context.Background(), q)

			// Assert
			require.ErrorIs(t, err, metering.ErrInvalidArgument)
			require.Zero(t, hourly.calls, "an invalid query must not reach the database")
		})
	}
}

func TestUsageService_GetProjectUsage_AcceptsTheSpanLimitsExactly(t *testing.T) {
	cases := map[string]metering.UsageQuery{
		"7 hour days":    {Granularity: metering.GranularityHour, End: utc(2026, 10, 1, 0).Add(7 * 24 * time.Hour)},
		"400 day days":   {Granularity: metering.GranularityDay, End: utc(2026, 10, 1, 0).AddDate(0, 0, 400)},
		"732 month days": {Granularity: metering.GranularityMonth, End: utc(2026, 10, 1, 0).AddDate(0, 0, 732)},
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			q.ProjectID, q.Start = testProject, utc(2026, 10, 1, 0)

			// Act
			_, err := newUsage(&fakeHourly{}, &fakeDaily{}).GetProjectUsage(context.Background(), q)

			// Assert
			require.NoError(t, err)
		})
	}
}

func TestUsageService_GetProjectUsage_Hour_SumsClustersAndAlignsTheRange(t *testing.T) {
	// Arrange: two clusters report the same hour; the range starts mid-hour.
	t0 := utc(2026, 10, 1, 3)
	hourly := &fakeHourly{rows: []meteringrepo.HourlyRow{
		hour("compute_cpu", "application", "c1", t0, dec("10")),
		hour("compute_cpu", "application", "c2", t0, dec("5")),
		hour("compute_cpu", "application", "c1", t0.Add(time.Hour), dec("7")),
	}}
	q := metering.UsageQuery{
		ProjectID: testProject, Start: t0.Add(30 * time.Minute), End: t0.Add(90 * time.Minute),
		Granularity: metering.GranularityHour,
	}

	// Act
	got, err := newUsage(hourly, &fakeDaily{}).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, hourly.gotProject)
	require.Equal(t, t0, hourly.gotFrom, "start rounds down to the hour")
	require.Equal(t, t0.Add(2*time.Hour), hourly.gotTo, "end rounds up to the hour")
	require.Len(t, got.Series, 1)
	require.Equal(t, "compute_cpu", got.Series[0].Meter)
	require.Empty(t, got.Series[0].Service, "group_by NONE leaves the service empty")
	require.Equal(t, "core_seconds", got.Series[0].Unit)
	require.Len(t, got.Series[0].Points, 2)
	require.True(t, got.Series[0].Points[0].Quantity.Equal(decimal.NewFromInt(15)))
	require.True(t, got.Series[0].Points[1].Quantity.Equal(decimal.NewFromInt(7)))
	require.Zero(t, got.IncompletePeriods)
}

func TestUsageService_GetProjectUsage_GroupByService_BreakdownSumsToTheTotal(t *testing.T) {
	// Arrange
	t0 := utc(2026, 10, 1, 3)
	hourly := &fakeHourly{rows: []meteringrepo.HourlyRow{
		hour("compute_cpu", "application", "c1", t0, dec("10")),
		hour("compute_cpu", "function", "c1", t0, dec("4")),
		hour("compute_cpu", "database", "c1", t0, dec("1")),
	}}
	base := metering.UsageQuery{
		ProjectID: testProject, Start: t0, End: t0.Add(time.Hour), Granularity: metering.GranularityHour,
	}
	byService := base
	byService.GroupBy = metering.GroupByService

	// Act
	total, err := newUsage(hourly, &fakeDaily{}).GetProjectUsage(context.Background(), base)
	require.NoError(t, err)
	split, err := newUsage(hourly, &fakeDaily{}).GetProjectUsage(context.Background(), byService)
	require.NoError(t, err)

	// Assert
	require.Len(t, total.Series, 1)
	require.Len(t, split.Series, 3)
	sum := decimal.Zero
	for _, s := range split.Series {
		require.NotEmpty(t, s.Service)
		sum = sum.Add(*s.Points[0].Quantity)
	}
	require.True(t, sum.Equal(*total.Series[0].Points[0].Quantity), "the breakdown must add up to the total")
}

func TestUsageService_GetProjectUsage_ServicesAndMetersNarrowBothTheTotalAndTheBreakdown(t *testing.T) {
	// Arrange
	t0 := utc(2026, 10, 1, 3)
	hourly := &fakeHourly{rows: []meteringrepo.HourlyRow{
		hour("compute_cpu", "application", "c1", t0, dec("10")),
		hour("compute_cpu", "function", "c1", t0, dec("4")),
		hour("compute_memory", "application", "c1", t0, dec("99")),
	}}
	q := metering.UsageQuery{
		ProjectID: testProject, Start: t0, End: t0.Add(time.Hour), Granularity: metering.GranularityHour,
		Meters: []string{"compute_cpu"}, Services: []string{"function"},
	}

	// Act
	got, err := newUsage(hourly, &fakeDaily{}).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	require.Len(t, got.Series, 1)
	require.Equal(t, "compute_cpu", got.Series[0].Meter)
	require.True(t, got.Series[0].Points[0].Quantity.Equal(decimal.NewFromInt(4)), "only the function service is summed")
}

func TestUsageService_GetProjectUsage_NeverReturnsAnotherProjectsRows(t *testing.T) {
	// Arrange: a repository bug (or a shared fake) hands back a foreign row.
	t0 := utc(2026, 10, 1, 3)
	foreign := hour("compute_cpu", "application", "c1", t0, dec("1000"))
	foreign.ProjectID = "proj-other"
	mine := hour("compute_cpu", "application", "c1", t0, dec("1"))
	q := metering.UsageQuery{
		ProjectID: testProject, Start: t0, End: t0.Add(time.Hour), Granularity: metering.GranularityHour,
	}

	// Act
	got, err := newUsage(&fakeHourly{rows: []meteringrepo.HourlyRow{foreign, mine}}, &fakeDaily{}).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	require.Len(t, got.Series, 1)
	require.True(t, got.Series[0].Points[0].Quantity.Equal(decimal.NewFromInt(1)))
}

func TestUsageService_GetProjectUsage_MissingHoursAreIncompleteAndNeverZero(t *testing.T) {
	// Arrange: hour 3 has one complete and one missing cluster; hour 4 is missing entirely.
	t0 := utc(2026, 10, 1, 3)
	hourly := &fakeHourly{rows: []meteringrepo.HourlyRow{
		hour("compute_cpu", "application", "c1", t0, dec("10")),
		hour("compute_cpu", "application", "c2", t0, nil),
		hour("compute_cpu", "application", "c1", t0.Add(time.Hour), nil),
	}}
	q := metering.UsageQuery{
		ProjectID: testProject, Start: t0, End: t0.Add(2 * time.Hour), Granularity: metering.GranularityHour,
	}

	// Act
	got, err := newUsage(hourly, &fakeDaily{}).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	points := got.Series[0].Points
	require.Len(t, points, 2)
	require.False(t, points[0].Complete)
	require.True(t, points[0].Quantity.Equal(decimal.NewFromInt(10)), "the complete part is still summed")
	require.False(t, points[1].Complete)
	require.Nil(t, points[1].Quantity, "no complete part is nil, not 0")
	require.Equal(t, 2, got.IncompletePeriods)
}

func TestUsageService_GetProjectUsage_Day_UsesTheRollupForSettledDaysAndHourlyForTheRest(t *testing.T) {
	// Arrange: Oct 1 is rolled up (its hourly rows still exist and must not be added again);
	// Oct 2 is not rolled up yet, so it is built from hourly rows and flagged as unsettled.
	d1, d2 := utc(2026, 10, 1, 0), utc(2026, 10, 2, 0)
	daily := &fakeDaily{rows: []meteringrepo.DailyRow{day("compute_cpu", "application", d1, dec("240"), 0)}}
	hourly := &fakeHourly{rows: []meteringrepo.HourlyRow{
		hour("compute_cpu", "application", "c1", d1.Add(5*time.Hour), dec("10")),
		hour("compute_cpu", "application", "c1", d2.Add(1*time.Hour), dec("3")),
		hour("compute_cpu", "application", "c1", d2.Add(2*time.Hour), dec("4")),
	}}
	q := metering.UsageQuery{
		ProjectID: testProject, Start: d1, End: d2.Add(24 * time.Hour), Granularity: metering.GranularityDay,
	}

	// Act
	got, err := newUsage(hourly, daily).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, daily.gotProject)
	points := got.Series[0].Points
	require.Len(t, points, 2)
	require.True(t, points[0].Start.Equal(d1))
	require.True(t, points[0].Quantity.Equal(decimal.NewFromInt(240)), "the rolled-up day is not double counted")
	require.True(t, points[0].Complete)
	require.True(t, points[1].Start.Equal(d2))
	require.True(t, points[1].Quantity.Equal(decimal.NewFromInt(7)))
	require.False(t, points[1].Complete, "a day that is not rolled up yet may still change")
	require.Equal(t, 1, got.IncompletePeriods)
}

func TestUsageService_GetProjectUsage_Day_CarriesTheRollupsMissingHours(t *testing.T) {
	// Arrange
	d1 := utc(2026, 10, 1, 0)
	daily := &fakeDaily{rows: []meteringrepo.DailyRow{
		day("compute_cpu", "application", d1, dec("100"), 3),
		day("build", "build", d1, nil, 24),
	}}
	q := metering.UsageQuery{ProjectID: testProject, Start: d1, End: d1.Add(24 * time.Hour), Granularity: metering.GranularityDay}

	// Act
	got, err := newUsage(&fakeHourly{}, daily).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	require.Len(t, got.Series, 2)
	for _, s := range got.Series {
		require.False(t, s.Points[0].Complete)
		if s.Meter == "build" {
			require.Nil(t, s.Points[0].Quantity)
		}
	}
	require.Equal(t, 2, got.IncompletePeriods)
}

func TestUsageService_GetProjectUsage_Month_SumsTheDaysAndFlagsAnIncompleteDay(t *testing.T) {
	// Arrange: October has two complete days and one incomplete; November has one complete day.
	daily := &fakeDaily{rows: []meteringrepo.DailyRow{
		day("compute_cpu", "application", utc(2026, 10, 30, 0), dec("100"), 0),
		day("compute_cpu", "application", utc(2026, 10, 31, 0), dec("50"), 2),
		day("compute_cpu", "application", utc(2026, 11, 1, 0), dec("7"), 0),
	}}
	q := metering.UsageQuery{
		ProjectID: testProject, Start: utc(2026, 10, 15, 0), End: utc(2026, 11, 20, 0), Granularity: metering.GranularityMonth,
	}

	// Act
	got, err := newUsage(&fakeHourly{}, daily).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	points := got.Series[0].Points
	require.Len(t, points, 2)
	require.True(t, points[0].Start.Equal(utc(2026, 10, 1, 0)))
	require.True(t, points[0].Quantity.Equal(decimal.NewFromInt(150)))
	require.False(t, points[0].Complete)
	require.True(t, points[1].Start.Equal(utc(2026, 11, 1, 0)))
	require.True(t, points[1].Quantity.Equal(decimal.NewFromInt(7)))
	require.True(t, points[1].Complete)
	require.Equal(t, 1, got.IncompletePeriods)
}

func TestUsageService_GetProjectUsage_OrdersSeriesByCatalogThenService(t *testing.T) {
	// Arrange
	t0 := utc(2026, 10, 1, 3)
	hourly := &fakeHourly{rows: []meteringrepo.HourlyRow{
		hour("object_storage", "storage", "", t0, dec("1")),
		hour("compute_memory", "function", "c1", t0, dec("1")),
		hour("compute_memory", "application", "c1", t0, dec("1")),
		hour("compute_cpu", "application", "c1", t0, dec("1")),
	}}
	q := metering.UsageQuery{
		ProjectID: testProject, Start: t0, End: t0.Add(time.Hour), Granularity: metering.GranularityHour,
		GroupBy: metering.GroupByService,
	}

	// Act
	got, err := newUsage(hourly, &fakeDaily{}).GetProjectUsage(context.Background(), q)

	// Assert
	require.NoError(t, err)
	var order []string
	for _, s := range got.Series {
		order = append(order, s.Meter+"/"+s.Service)
	}
	require.Equal(t, []string{"compute_cpu/application", "compute_memory/application", "compute_memory/function", "object_storage/storage"}, order)
}

func TestUsageService_GetProjectUsage_ReaderFailuresAreNotInvalidArguments(t *testing.T) {
	// Arrange
	q := metering.UsageQuery{
		ProjectID: testProject, Start: utc(2026, 10, 1, 0), End: utc(2026, 10, 2, 0), Granularity: metering.GranularityHour,
	}
	boom := errors.New("pg down")

	// Act
	_, err := newUsage(&fakeHourly{err: boom}, &fakeDaily{}).GetProjectUsage(context.Background(), q)

	// Assert
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, metering.ErrInvalidArgument)
}
