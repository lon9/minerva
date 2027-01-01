package metering

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/lon9/minerva/db/meteringrepo"
)

// Span limits of a usage query (metering-service-design.md 6.1): the response is not paged, so
// the range is bounded by what one answer may hold.
const (
	maxHourSpan  = 7 * 24 * time.Hour
	maxDaySpan   = 400 * 24 * time.Hour
	maxMonthSpan = 732 * 24 * time.Hour
)

// HourlyReader is what UsageService needs from usage_hourly.
type HourlyReader interface {
	List(ctx context.Context, projectID string, from, to time.Time) ([]meteringrepo.HourlyRow, error)
}

// DailyReader is what UsageService needs from usage_daily.
type DailyReader interface {
	List(ctx context.Context, projectID string, from, to time.Time) ([]meteringrepo.DailyRow, error)
}

// UsageService answers MeteringService.GetProjectUsage from usage_hourly and usage_daily.
type UsageService struct {
	hourly HourlyReader
	daily  DailyReader
}

// NewUsageService wires a UsageService.
func NewUsageService(hourly HourlyReader, daily DailyReader) *UsageService {
	return &UsageService{hourly: hourly, daily: daily}
}

// usageItem is one stored row reduced to what a series needs.
type usageItem struct {
	meter, service, unit string
	bucket               time.Time
	quantity             *decimal.Decimal
	complete             bool
}

// GetProjectUsage returns projectID's usage as series of the requested granularity. HOUR reads
// usage_hourly. DAY and MONTH read usage_daily for the days that are rolled up, and usage_hourly
// for the later days that are not yet: those are shown but never complete, because the late
// window may still change them. A period is complete only when every row in it is; its quantity
// sums the complete rows and is nil when none was (never 0).
func (u *UsageService) GetProjectUsage(ctx context.Context, q UsageQuery) (UsageResult, error) {
	if err := validateQuery(q); err != nil {
		return UsageResult{}, err
	}
	var (
		items []usageItem
		err   error
	)
	if q.Granularity == GranularityHour {
		items, err = u.hourItems(ctx, q)
	} else {
		items, err = u.dayItems(ctx, q)
	}
	if err != nil {
		return UsageResult{}, err
	}
	return buildResult(q, items), nil
}

func validateQuery(q UsageQuery) error {
	if q.ProjectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !q.End.After(q.Start) {
		return invalidArgument("end must be after start")
	}
	var limit time.Duration
	switch q.Granularity {
	case GranularityHour:
		limit = maxHourSpan
	case GranularityDay:
		limit = maxDaySpan
	case GranularityMonth:
		limit = maxMonthSpan
	default:
		return invalidArgument("granularity must be HOUR, DAY or MONTH")
	}
	if q.End.Sub(q.Start) > limit {
		return invalidArgument("the range is longer than %d days for this granularity", int(limit/(24*time.Hour)))
	}
	known := map[string]bool{}
	for _, m := range meters {
		known[m.Name] = true
	}
	for _, name := range q.Meters {
		if !known[name] {
			return invalidArgument("unknown meter %q", name)
		}
	}
	return nil
}

func (u *UsageService) hourItems(ctx context.Context, q UsageQuery) ([]usageItem, error) {
	rows, err := u.hourly.List(ctx, q.ProjectID, floorHour(q.Start), ceilHour(q.End))
	if err != nil {
		return nil, fmt.Errorf("metering: read hourly usage: %w", err)
	}
	f := newRowFilter(q)
	var items []usageItem
	for _, r := range rows {
		if f.keep(r.ProjectID, r.OrganizationID, r.Meter, r.Service) {
			items = append(items, usageItem{r.Meter, r.Service, r.Unit, r.PeriodStart.UTC(), r.Quantity, r.Complete})
		}
	}
	return items, nil
}

func (u *UsageService) dayItems(ctx context.Context, q UsageQuery) ([]usageItem, error) {
	from, to := floorDay(q.Start), ceilDay(q.End)
	if q.Granularity == GranularityMonth {
		from, to = floorMonth(q.Start), ceilMonth(q.End)
	}
	dailyRows, err := u.daily.List(ctx, q.ProjectID, from, to)
	if err != nil {
		return nil, fmt.Errorf("metering: read daily usage: %w", err)
	}
	f := newRowFilter(q)
	var items []usageItem
	var lastRolled time.Time
	for _, r := range dailyRows {
		if r.ProjectID != q.ProjectID || (q.OrganizationID != "" && r.OrganizationID != q.OrganizationID) {
			continue
		}
		if d := r.PeriodDay.UTC(); d.After(lastRolled) {
			lastRolled = d
		}
		if f.keep(r.ProjectID, r.OrganizationID, r.Meter, r.Service) {
			items = append(items, usageItem{r.Meter, r.Service, r.Unit, r.PeriodDay.UTC(), r.Quantity, r.Complete})
		}
	}
	// The days after the last rolled-up one are not rolled up yet. A day that failed to roll up
	// before a later one did shows up once its retry succeeds.
	hourlyFrom := from
	if !lastRolled.IsZero() && lastRolled.AddDate(0, 0, 1).After(hourlyFrom) {
		hourlyFrom = lastRolled.AddDate(0, 0, 1)
	}
	if !hourlyFrom.Before(to) {
		return items, nil
	}
	hourlyRows, err := u.hourly.List(ctx, q.ProjectID, hourlyFrom, to)
	if err != nil {
		return nil, fmt.Errorf("metering: read hourly usage: %w", err)
	}
	for _, r := range hourlyRows {
		if f.keep(r.ProjectID, r.OrganizationID, r.Meter, r.Service) {
			items = append(items, usageItem{r.Meter, r.Service, r.Unit, floorDay(r.PeriodStart), r.Quantity, false})
		}
	}
	return items, nil
}

// rowFilter keeps the rows a query asks for. The project check is a second line behind the
// repositories' WHERE project_id, so a foreign row can never reach a response.
type rowFilter struct {
	projectID string
	// organizationID, when set, keeps only the rows recorded under that Organization
	// (GetOrganizationProjectUsage).
	organizationID string
	meters         map[string]bool
	services       map[string]bool
}

func newRowFilter(q UsageQuery) rowFilter {
	f := rowFilter{projectID: q.ProjectID, organizationID: q.OrganizationID}
	if len(q.Meters) > 0 {
		f.meters = map[string]bool{}
		for _, m := range q.Meters {
			f.meters[m] = true
		}
	}
	if len(q.Services) > 0 {
		f.services = map[string]bool{}
		for _, s := range q.Services {
			f.services[s] = true
		}
	}
	return f
}

func (f rowFilter) keep(projectID, organizationID, meter, service string) bool {
	return projectID == f.projectID &&
		(f.organizationID == "" || organizationID == f.organizationID) &&
		(f.meters == nil || f.meters[meter]) &&
		(f.services == nil || f.services[service])
}

type usageSeriesKey struct{ meter, service string }

type pointAcc struct {
	quantity *decimal.Decimal
	complete bool
}

type seriesAcc struct {
	unit   string
	points map[time.Time]*pointAcc
}

func buildResult(q UsageQuery, items []usageItem) UsageResult {
	all := map[usageSeriesKey]*seriesAcc{}
	for _, it := range items {
		key := usageSeriesKey{meter: it.meter}
		if q.GroupBy == GroupByService {
			key.service = it.service
		}
		a := all[key]
		if a == nil {
			a = &seriesAcc{points: map[time.Time]*pointAcc{}}
			all[key] = a
		}
		if a.unit == "" {
			a.unit = it.unit
		}
		bucket := it.bucket
		if q.Granularity == GranularityMonth {
			bucket = floorMonth(bucket)
		}
		p := a.points[bucket]
		if p == nil {
			p = &pointAcc{complete: true}
			a.points[bucket] = p
		}
		p.complete = p.complete && it.complete
		if it.quantity != nil {
			sum := *it.quantity
			if p.quantity != nil {
				sum = sum.Add(*p.quantity)
			}
			p.quantity = &sum
		}
	}
	keys := make([]usageSeriesKey, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if mi, mj := meterIndex(keys[i].meter), meterIndex(keys[j].meter); mi != mj {
			return mi < mj
		}
		if keys[i].meter != keys[j].meter {
			return keys[i].meter < keys[j].meter
		}
		return keys[i].service < keys[j].service
	})
	result := UsageResult{Series: make([]UsageSeries, 0, len(keys))}
	for _, k := range keys {
		series := all[k].toSeries(k)
		for _, p := range series.Points {
			if !p.Complete {
				result.IncompletePeriods++
			}
		}
		result.Series = append(result.Series, series)
	}
	return result
}

func (a *seriesAcc) toSeries(k usageSeriesKey) UsageSeries {
	starts := make([]time.Time, 0, len(a.points))
	for s := range a.points {
		starts = append(starts, s)
	}
	slices.SortFunc(starts, func(x, y time.Time) int { return x.Compare(y) })
	series := UsageSeries{Meter: k.meter, Service: k.service, Unit: a.unit, Points: make([]UsagePoint, 0, len(starts))}
	for _, s := range starts {
		p := a.points[s]
		series.Points = append(series.Points, UsagePoint{Start: s, Quantity: p.quantity, Complete: p.complete})
	}
	return series
}

// meterIndex orders series by the catalog; a meter the catalog no longer lists goes last.
func meterIndex(name string) int {
	for i, m := range meters {
		if m.Name == name {
			return i
		}
	}
	return len(meters)
}

func floorHour(t time.Time) time.Time { return t.UTC().Truncate(time.Hour) }

func ceilHour(t time.Time) time.Time {
	f := floorHour(t)
	if f.Equal(t) {
		return f
	}
	return f.Add(time.Hour)
}

func floorDay(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

func ceilDay(t time.Time) time.Time {
	f := floorDay(t)
	if f.Equal(t) {
		return f
	}
	return f.AddDate(0, 0, 1)
}

func floorMonth(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func ceilMonth(t time.Time) time.Time {
	f := floorMonth(t)
	if f.Equal(t) {
		return f
	}
	return f.AddDate(0, 1, 0)
}
