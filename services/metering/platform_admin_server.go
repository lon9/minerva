package metering

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/shopspring/decimal"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/meteringrepo"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/pagetoken"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
)

const (
	// AuditActionExport is the audit action ExportUsage records (audit-log-design.md 4.1).
	AuditActionExport = "metering.usage.export"

	// platformScopeProjectID is the internal Project platform-scope audit events are filed
	// under; it mirrors services/project.InternalProjectID.
	platformScopeProjectID = "00000000-0000-0000-0000-000000000000"

	maxOrganizationUsageSpan = maxDaySpan
	maxExportDaySpan         = 732 * 24 * time.Hour
	maxExportHourSpan        = 31 * 24 * time.Hour

	defaultAcrossProjectsPageSize = 50
	maxAcrossProjectsPageSize     = 200
	defaultExportBatchSize        = 500

	// collectorStatusWindow is how far back GetCollectorStatus looks.
	collectorStatusWindow = 7 * 24 * time.Hour
	maxFailedPeriodsShown = 100

	rollupDailySource = "rollup:daily"
)

// platformDailyStore is what the Operator API reads from usage_daily.
type platformDailyStore interface {
	OrganizationTotals(ctx context.Context, organizationID string, from, to time.Time, meters []string) ([]meteringrepo.ProjectMeterTotal, error)
	TopProjects(ctx context.Context, meter string, from, to time.Time, limit, offset int) ([]meteringrepo.ProjectMeterTotal, error)
	Export(ctx context.Context, f meteringrepo.ExportFilter, after *meteringrepo.ExportKey, limit int) ([]meteringrepo.ExportRow, error)
}

// platformHourlyStore is what ExportUsage reads from usage_hourly.
type platformHourlyStore interface {
	Export(ctx context.Context, f meteringrepo.ExportFilter, after *meteringrepo.ExportKey, limit int) ([]meteringrepo.ExportRow, error)
}

// platformRunStore is what GetCollectorStatus reads from collector_runs.
type platformRunStore interface {
	ListSince(ctx context.Context, since time.Time) ([]meteringrepo.CollectorRun, error)
}

// PlatformAdminServer implements the Operator-or-trusted-system-service MeteringPlatformAdminService on
// metering-admin's internal listener. It is guarded by the is_operator claim alone (ADR-0023),
// so a trusted system service is refused too; it is a separate service from the tenant
// MeteringService so that only Operators reach it.
type PlatformAdminServer struct {
	meteringv1connect.UnimplementedMeteringPlatformAdminServiceHandler
	daily       platformDailyStore
	hourly      platformHourlyStore
	runs        platformRunStore
	audit       auditlog.Recorder
	now         func() time.Time
	exportBatch int
	logger      *slog.Logger
}

var _ meteringv1connect.MeteringPlatformAdminServiceHandler = (*PlatformAdminServer)(nil)

// PlatformOption configures optional PlatformAdminServer collaborators.
type PlatformOption func(*PlatformAdminServer)

// WithPlatformAuditRecorder makes ExportUsage record a metering.usage.export event.
func WithPlatformAuditRecorder(r auditlog.Recorder) PlatformOption {
	return func(s *PlatformAdminServer) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithPlatformClock replaces the clock GetCollectorStatus measures lag against.
func WithPlatformClock(now func() time.Time) PlatformOption {
	return func(s *PlatformAdminServer) { s.now = now }
}

// WithExportBatchSize sets how many rows one ExportUsage message carries.
func WithExportBatchSize(n int) PlatformOption {
	return func(s *PlatformAdminServer) {
		if n > 0 {
			s.exportBatch = n
		}
	}
}

// NewPlatformAdminServer wires the server.
func NewPlatformAdminServer(daily platformDailyStore, hourly platformHourlyStore, runs platformRunStore, opts ...PlatformOption) *PlatformAdminServer {
	s := &PlatformAdminServer{
		daily: daily, hourly: hourly, runs: runs, audit: auditlog.Discard,
		now: time.Now, exportBatch: defaultExportBatchSize, logger: slog.Default(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *PlatformAdminServer) GetOrganizationUsage(ctx context.Context, req *meteringv1.GetOrganizationUsageRequest) (*meteringv1.GetOrganizationUsageResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	msg := req
	if msg.GetOrganizationId() == "" {
		return nil, s.connectError(ctx, invalidArgument("organization_id must not be empty"))
	}
	from, to, err := dayRange(msg.GetStartTime(), msg.GetEndTime(), maxOrganizationUsageSpan)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := checkKnownMeters(msg.GetMeters()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	totals, err := s.daily.OrganizationTotals(ctx, msg.GetOrganizationId(), from, to, msg.GetMeters())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return organizationUsageToProto(totals), nil
}

func (s *PlatformAdminServer) ListUsageAcrossProjects(ctx context.Context, req *meteringv1.ListUsageAcrossProjectsRequest) (*meteringv1.ListUsageAcrossProjectsResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	msg := req
	def, ok := meterByName(msg.GetMeter())
	if !ok {
		return nil, s.connectError(ctx, invalidArgument("unknown meter %q", msg.GetMeter()))
	}
	from, to, err := dayRange(msg.GetStartTime(), msg.GetEndTime(), maxOrganizationUsageSpan)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	offset, err := decodeOffset(msg.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	limit := apipage.Clamp(int(msg.GetPageSize()), defaultAcrossProjectsPageSize, maxAcrossProjectsPageSize)
	rows, err := s.daily.TopProjects(ctx, def.Name, from, to, limit+1, offset)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	resp := &meteringv1.ListUsageAcrossProjectsResponse{Unit: def.Unit}
	if len(rows) > limit {
		rows = rows[:limit]
		resp.NextPageToken = pagetoken.EncodeName(strconv.Itoa(offset + limit))
	}
	for _, r := range rows {
		resp.Projects = append(resp.Projects, &meteringv1.ProjectMeterUsage{
			ProjectId: r.ProjectID, OrganizationId: r.OrganizationID,
			Quantity: quantityString(r.Quantity), IncompleteHours: int32(r.IncompleteHours),
		})
	}
	return resp, nil
}

func (s *PlatformAdminServer) ExportUsage(ctx context.Context, req *meteringv1.ExportUsageRequest, stream meteringv1connect.MeteringPlatformAdminServiceExportUsageServerStream) error {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return err
	}
	msg := req
	reason := strings.TrimSpace(msg.GetReason())
	if reason == "" {
		return s.connectError(ctx, invalidArgument("reason is required"))
	}
	var from, to time.Time
	var err error
	var read func(context.Context, meteringrepo.ExportFilter, *meteringrepo.ExportKey, int) ([]meteringrepo.ExportRow, error)
	switch msg.GetGranularity() {
	case meteringv1.Granularity_GRANULARITY_DAY:
		from, to, err = dayRange(msg.GetStartTime(), msg.GetEndTime(), maxExportDaySpan)
		read = s.daily.Export
	case meteringv1.Granularity_GRANULARITY_HOUR:
		from, to, err = hourRange(msg.GetStartTime(), msg.GetEndTime(), maxExportHourSpan)
		read = s.hourly.Export
	default:
		err = invalidArgument("granularity must be HOUR or DAY")
	}
	if err != nil {
		return s.connectError(ctx, err)
	}
	// Recorded before the first row leaves: the access began even if the stream breaks.
	s.recordExport(ctx, msg, reason, from, to)

	filter := meteringrepo.ExportFilter{From: from, To: to, OrganizationID: msg.GetOrganizationId(), ProjectID: msg.GetProjectId()}
	var after *meteringrepo.ExportKey
	for {
		rows, err := read(ctx, filter, after, s.exportBatch)
		if err != nil {
			return s.connectError(ctx, err)
		}
		if len(rows) == 0 {
			return nil
		}
		out := make([]*meteringv1.UsageRecord, len(rows))
		for i, r := range rows {
			out[i] = exportRowToProto(r)
		}
		if err := stream.Send(&meteringv1.ExportUsageResponse{Records: out}); err != nil {
			return err
		}
		if len(rows) < s.exportBatch {
			return nil
		}
		key := rows[len(rows)-1].Key()
		after = &key
	}
}

func (s *PlatformAdminServer) GetCollectorStatus(ctx context.Context, req *meteringv1.GetCollectorStatusRequest) (*meteringv1.GetCollectorStatusResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	runs, err := s.runs.ListSince(ctx, now.Add(-collectorStatusWindow).Truncate(time.Hour))
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &meteringv1.GetCollectorStatusResponse{Sources: collectorStatuses(runs, now)}, nil
}

func (s *PlatformAdminServer) recordExport(ctx context.Context, msg *meteringv1.ExportUsageRequest, reason string, from, to time.Time) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	metadata, err := json.Marshal(map[string]string{
		"reason": reason, "granularity": msg.GetGranularity().String(),
		"start": from.Format(time.RFC3339), "end": to.Format(time.RFC3339),
		"organization_id": msg.GetOrganizationId(), "project_id": msg.GetProjectId(),
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "metering: encode export audit metadata", "error", err)
		return
	}
	// The guard admits an Operator or a trusted system service (platform automation).
	actorType := auditlog.ActorServiceAccount
	if c.IsOperator {
		actorType = auditlog.ActorOperator
	}
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    platformScopeProjectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       AuditActionExport,
		ResourceType: "usage",
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(string(metadata), c.ClientID),
	})
}

func (s *PlatformAdminServer) connectError(ctx context.Context, err error) error {
	if errors.Is(err, ErrInvalidArgument) {
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	return connecterr.Internal(ctx, s.logger, "metering", err)
}

// dayRange validates [start, end) and widens it to UTC day boundaries.
func dayRange(start, end *timestamppb.Timestamp, limit time.Duration) (time.Time, time.Time, error) {
	return widenedRange(start, end, limit, floorDay, ceilDay)
}

func hourRange(start, end *timestamppb.Timestamp, limit time.Duration) (time.Time, time.Time, error) {
	return widenedRange(start, end, limit, floorHour, ceilHour)
}

func widenedRange(start, end *timestamppb.Timestamp, limit time.Duration, floor, ceil func(time.Time) time.Time) (time.Time, time.Time, error) {
	if start == nil || end == nil {
		return time.Time{}, time.Time{}, invalidArgument("start and end are required")
	}
	from, to := floor(start.AsTime()), ceil(end.AsTime())
	if !to.After(from) {
		return time.Time{}, time.Time{}, invalidArgument("end must be after start")
	}
	if to.Sub(from) > limit {
		return time.Time{}, time.Time{}, invalidArgument("the range is longer than %d days", int(limit/(24*time.Hour)))
	}
	return from, to, nil
}

func checkKnownMeters(names []string) error {
	for _, name := range names {
		if _, ok := meterByName(name); !ok {
			return invalidArgument("unknown meter %q", name)
		}
	}
	return nil
}

func meterByName(name string) (MeterDef, bool) {
	for _, m := range meters {
		if m.Name == name {
			return m, true
		}
	}
	return MeterDef{}, false
}

func decodeOffset(token string) (int, error) {
	raw, err := pagetoken.DecodeName(token)
	if err != nil {
		return 0, invalidArgument("page_token is not valid")
	}
	if raw == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(raw)
	if err != nil || offset < 0 {
		return 0, invalidArgument("page_token is not valid")
	}
	return offset, nil
}

func quantityString(q *decimal.Decimal) *string {
	if q == nil {
		return nil
	}
	s := q.String()
	return &s
}

// organizationUsageToProto sums the per-project rows into per-meter totals (a total is absent
// when no project had a complete quantity) and groups them by project.
func organizationUsageToProto(rows []meteringrepo.ProjectMeterTotal) *meteringv1.GetOrganizationUsageResponse {
	type acc struct {
		unit       string
		quantity   *decimal.Decimal
		incomplete int
	}
	totals := map[string]*acc{}
	resp := &meteringv1.GetOrganizationUsageResponse{}
	var current *meteringv1.ProjectUsage
	for _, r := range rows {
		a := totals[r.Meter]
		if a == nil {
			a = &acc{unit: r.Unit}
			totals[r.Meter] = a
		}
		a.incomplete += r.IncompleteHours
		if r.Quantity != nil {
			sum := *r.Quantity
			if a.quantity != nil {
				sum = sum.Add(*a.quantity)
			}
			a.quantity = &sum
		}
		if current == nil || current.ProjectId != r.ProjectID {
			current = &meteringv1.ProjectUsage{ProjectId: r.ProjectID}
			resp.Projects = append(resp.Projects, current)
		}
		current.Meters = append(current.Meters, &meteringv1.MeterTotal{
			Meter: r.Meter, Unit: r.Unit, Quantity: quantityString(r.Quantity), IncompleteHours: int32(r.IncompleteHours),
		})
	}
	names := make([]string, 0, len(totals))
	for name := range totals {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if mi, mj := meterIndex(names[i]), meterIndex(names[j]); mi != mj {
			return mi < mj
		}
		return names[i] < names[j]
	})
	for _, name := range names {
		a := totals[name]
		resp.Totals = append(resp.Totals, &meteringv1.MeterTotal{
			Meter: name, Unit: a.unit, Quantity: quantityString(a.quantity), IncompleteHours: int32(a.incomplete),
		})
	}
	return resp
}

func exportRowToProto(r meteringrepo.ExportRow) *meteringv1.UsageRecord {
	return &meteringv1.UsageRecord{
		ProjectId: r.ProjectID, ClusterId: r.ClusterID, Service: r.Service, Meter: r.Meter,
		PeriodStartTime: timestamppb.New(r.Period), OrganizationId: r.OrganizationID,
		Quantity: quantityString(r.Quantity), Unit: r.Unit, Complete: r.Complete,
		IncompleteHours: int32(r.IncompleteHours),
	}
}

// collectorStatuses folds collector_runs (ordered by source, then period) into one status per
// source. Lag is measured from the end of the newest ok period, which is a day long for the
// daily rollup and an hour for every collector.
func collectorStatuses(runs []meteringrepo.CollectorRun, now time.Time) []*meteringv1.CollectorSourceStatus {
	bySource := map[string]*meteringv1.CollectorSourceStatus{}
	lastFailedAt := map[string]time.Time{}
	var order []string
	for _, run := range runs {
		st := bySource[run.Source]
		if st == nil {
			st = &meteringv1.CollectorSourceStatus{Source: run.Source}
			bySource[run.Source] = st
			order = append(order, run.Source)
		}
		switch run.Status {
		case meteringrepo.RunOK:
			if st.LastOkPeriodStartTime == nil || run.PeriodStart.After(st.LastOkPeriodStartTime.AsTime()) {
				st.LastOkPeriodStartTime = timestamppb.New(run.PeriodStart)
				lag := int64(now.Sub(run.PeriodStart.Add(periodLength(run.Source))).Seconds())
				st.LagSeconds = &lag
			}
		case meteringrepo.RunFailed:
			if len(st.FailedPeriodStartTimes) < maxFailedPeriodsShown {
				st.FailedPeriodStartTimes = append(st.FailedPeriodStartTimes, timestamppb.New(run.PeriodStart))
			}
			if !run.PeriodStart.Before(lastFailedAt[run.Source]) {
				lastFailedAt[run.Source] = run.PeriodStart
				st.LastError = run.LastError
			}
		case meteringrepo.RunGap:
			st.GapPeriods++
		}
	}
	sort.Strings(order)
	out := make([]*meteringv1.CollectorSourceStatus, len(order))
	for i, source := range order {
		out[i] = bySource[source]
	}
	return out
}

func periodLength(source string) time.Duration {
	if source == rollupDailySource {
		return 24 * time.Hour
	}
	return time.Hour
}
