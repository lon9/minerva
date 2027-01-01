package metering_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/meteringrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/metering"
)

// fakeDailyStore serves the daily side of the Operator API and counts every call.
type fakeDailyStore struct {
	totals    []meteringrepo.ProjectMeterTotal
	top       []meteringrepo.ProjectMeterTotal
	exported  []meteringrepo.ExportRow
	calls     int
	gotOrg    string
	gotFrom   time.Time
	gotTo     time.Time
	gotMeters []string
	gotLimit  int
	gotOffset int
	gotFilter meteringrepo.ExportFilter
}

func (f *fakeDailyStore) OrganizationTotals(_ context.Context, org string, from, to time.Time, meters []string) ([]meteringrepo.ProjectMeterTotal, error) {
	f.calls++
	f.gotOrg, f.gotFrom, f.gotTo, f.gotMeters = org, from, to, meters
	return f.totals, nil
}

func (f *fakeDailyStore) TopProjects(_ context.Context, meter string, from, to time.Time, limit, offset int) ([]meteringrepo.ProjectMeterTotal, error) {
	f.calls++
	f.gotMeters, f.gotFrom, f.gotTo, f.gotLimit, f.gotOffset = []string{meter}, from, to, limit, offset
	if offset >= len(f.top) {
		return nil, nil
	}
	return f.top[offset:min(offset+limit, len(f.top))], nil
}

func (f *fakeDailyStore) Export(_ context.Context, filter meteringrepo.ExportFilter, after *meteringrepo.ExportKey, limit int) ([]meteringrepo.ExportRow, error) {
	f.calls++
	f.gotFilter = filter
	return pageAfter(f.exported, after, limit), nil
}

type fakeHourlyStore struct {
	exported []meteringrepo.ExportRow
	calls    int
}

func (f *fakeHourlyStore) Export(_ context.Context, _ meteringrepo.ExportFilter, after *meteringrepo.ExportKey, limit int) ([]meteringrepo.ExportRow, error) {
	f.calls++
	return pageAfter(f.exported, after, limit), nil
}

func pageAfter(rows []meteringrepo.ExportRow, after *meteringrepo.ExportKey, limit int) []meteringrepo.ExportRow {
	start := 0
	if after != nil {
		for i, r := range rows {
			if r.Key() == *after {
				start = i + 1
			}
		}
	}
	return rows[start:min(start+limit, len(rows))]
}

type fakeRunStore struct {
	runs     []meteringrepo.CollectorRun
	calls    int
	gotSince time.Time
}

func (f *fakeRunStore) ListSince(_ context.Context, since time.Time) ([]meteringrepo.CollectorRun, error) {
	f.calls++
	f.gotSince = since
	return f.runs, nil
}

var platformNow = time.Date(2026, 10, 23, 12, 30, 0, 0, time.UTC)

type platformFixture struct {
	daily  *fakeDailyStore
	hourly *fakeHourlyStore
	runs   *fakeRunStore
	audit  *auditlogtest.Recorder
	client meteringv1connect.MeteringPlatformAdminServiceClient
}

func newPlatformFixture(t *testing.T) *platformFixture {
	t.Helper()
	f := &platformFixture{daily: &fakeDailyStore{}, hourly: &fakeHourlyStore{}, runs: &fakeRunStore{}, audit: &auditlogtest.Recorder{}}
	server := metering.NewPlatformAdminServer(f.daily, f.hourly, f.runs,
		metering.WithPlatformAuditRecorder(f.audit),
		metering.WithPlatformClock(func() time.Time { return platformNow }),
		metering.WithExportBatchSize(2))
	rpc := connect.NewServer()
	meteringv1connect.RegisterMeteringPlatformAdminServiceHandler(rpc, server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.client = meteringv1connect.NewMeteringPlatformAdminServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL, connecthttp.WithReadMaxBytes(0))))
	return f
}

type headerSetter func(http.Header)

func asOperator(h http.Header) {
	h.Set(forwardauth.HeaderPrincipalType, "user")
	h.Set(forwardauth.HeaderPrincipalID, "op-1")
	h.Set(forwardauth.HeaderPrincipalOperator, "true")
}

func operatorReq[T any](msg *T) *T {
	req := msg
	asOperator(connecttest.Header(req))
	return req
}

func octDay(d int) *timestamppb.Timestamp {
	return timestamppb.New(time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC))
}

func orgUsageRequest() *meteringv1.GetOrganizationUsageRequest {
	return &meteringv1.GetOrganizationUsageRequest{OrganizationId: "org-1", StartTime: octDay(1), EndTime: octDay(8)}
}

func exportRequest() *meteringv1.ExportUsageRequest {
	return &meteringv1.ExportUsageRequest{StartTime: octDay(1), EndTime: octDay(8), Granularity: meteringv1.Granularity_GRANULARITY_DAY, Reason: "monthly reconciliation"}
}

// TestPlatformAdminServer_DeniesEveryCallerThatIsNeitherOperatorNorTrustedOnEveryRPC is the first
// test on purpose: the guard admits an Operator or a trusted system service (platform automation,
// ADR-0023 amendment), so a tenant user must be refused before any store is read.
func TestPlatformAdminServer_DeniesEveryCallerThatIsNeitherOperatorNorTrustedOnEveryRPC(t *testing.T) {
	callers := map[string]headerSetter{
		"no identity headers": func(http.Header) {},
		"tenant user": func(h http.Header) {
			h.Set(forwardauth.HeaderPrincipalType, "user")
			h.Set(forwardauth.HeaderPrincipalID, "user-1")
		},
	}
	calls := map[string]func(*platformFixture, headerSetter) error{
		"GetOrganizationUsage": func(f *platformFixture, as headerSetter) error {
			req := orgUsageRequest()
			as(connecttest.Header(req))
			_, err := f.client.GetOrganizationUsage(connecttest.ClientRequest(context.Background(), req))
			return err
		},
		"ListUsageAcrossProjects": func(f *platformFixture, as headerSetter) error {
			req := &meteringv1.ListUsageAcrossProjectsRequest{Meter: "compute_cpu", StartTime: octDay(1), EndTime: octDay(8)}
			as(connecttest.Header(req))
			_, err := f.client.ListUsageAcrossProjects(connecttest.ClientRequest(context.Background(), req))
			return err
		},
		"ExportUsage": func(f *platformFixture, as headerSetter) error {
			req := exportRequest()
			as(connecttest.Header(req))
			stream, err := f.client.ExportUsage(connecttest.ClientRequest(context.Background(), req))
			if err != nil {
				return err
			}
			defer stream.Close()
			var streamErr error
			for {
				_, err := stream.Receive()
				if err != nil {
					streamErr = err
					break
				}
			}
			if errors.Is(streamErr, io.EOF) {
				streamErr = nil
			}
			return streamErr
		},
		"GetCollectorStatus": func(f *platformFixture, as headerSetter) error {
			req := &meteringv1.GetCollectorStatusRequest{}
			as(connecttest.Header(req))
			_, err := f.client.GetCollectorStatus(connecttest.ClientRequest(context.Background(), req))
			return err
		},
	}
	for rpc, call := range calls {
		for who, as := range callers {
			t.Run(rpc+": "+who, func(t *testing.T) {
				// Arrange
				f := newPlatformFixture(t)

				// Act
				err := call(f, as)

				// Assert
				require.Error(t, err)
				require.Contains(t, []connect.Code{connect.CodePermissionDenied, connect.CodeUnauthenticated}, connect.CodeOf(err))
				require.Zero(t, f.daily.calls+f.hourly.calls+f.runs.calls, "no store is read for a refused caller")
				require.Empty(t, f.audit.Events)
			})
		}
	}
}

func asTrustedSystemService(h http.Header) {
	h.Set(forwardauth.HeaderPrincipalType, "service_account")
	h.Set(forwardauth.HeaderPrincipalID, "sa-automation")
	h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
}

func TestPlatformAdminServer_AdmitsATrustedSystemService(t *testing.T) {
	t.Run("GetCollectorStatus", func(t *testing.T) {
		// Arrange
		f := newPlatformFixture(t)
		req := &meteringv1.GetCollectorStatusRequest{}
		asTrustedSystemService(connecttest.Header(req))

		// Act
		_, err := f.client.GetCollectorStatus(connecttest.ClientRequest(context.Background(), req))

		// Assert
		require.NoError(t, err)
	})
	t.Run("ExportUsage records the service account as the actor", func(t *testing.T) {
		// Arrange
		f := newPlatformFixture(t)
		f.daily.exported = exportRows(1)
		req := exportRequest()
		asTrustedSystemService(connecttest.Header(req))

		// Act
		stream, err := f.client.ExportUsage(connecttest.ClientRequest(context.Background(), req))
		require.NoError(t, err)
		var streamErr error
		for {
			_, err := stream.Receive()
			if err != nil {
				streamErr = err
				break
			}
		}
		if errors.Is(streamErr, io.EOF) {
			streamErr = nil
		}
		require.NoError(t, streamErr)
		stream.Close()

		// Assert
		require.Len(t, f.audit.Events, 1)
		require.Equal(t, auditlog.ActorServiceAccount, f.audit.Events[0].ActorType)
		require.Equal(t, "sa-automation", f.audit.Events[0].ActorID)
	})
}

func TestGetOrganizationUsage_SumsTotalsPerMeterAndListsProjects(t *testing.T) {
	// Arrange
	f := newPlatformFixture(t)
	f.daily.totals = []meteringrepo.ProjectMeterTotal{
		{ProjectID: "p1", Meter: "compute_cpu", Unit: "core_seconds", Quantity: dec("10"), IncompleteHours: 1},
		{ProjectID: "p1", Meter: "compute_memory", Unit: "byte_seconds", Quantity: nil, IncompleteHours: 24},
		{ProjectID: "p2", Meter: "compute_cpu", Unit: "core_seconds", Quantity: dec("5"), IncompleteHours: 2},
	}
	msg := orgUsageRequest()
	msg.StartTime = timestamppb.New(time.Date(2026, 10, 1, 7, 0, 0, 0, time.UTC))
	msg.Meters = []string{"compute_cpu", "compute_memory"}

	// Act
	resp, err := f.client.GetOrganizationUsage(connecttest.ClientRequest(context.Background(), operatorReq(msg)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "org-1", f.daily.gotOrg)
	require.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), f.daily.gotFrom, "start rounds down to the UTC day")
	require.Equal(t, []string{"compute_cpu", "compute_memory"}, f.daily.gotMeters)
	require.Len(t, resp.Totals, 2)
	cpu := resp.Totals[0]
	require.Equal(t, "compute_cpu", cpu.Meter)
	require.Equal(t, "15", cpu.GetQuantity())
	require.Equal(t, int32(3), cpu.IncompleteHours)
	mem := resp.Totals[1]
	require.Nil(t, mem.Quantity, "a meter with no complete day stays absent, not 0")
	require.Len(t, resp.Projects, 2)
	require.Equal(t, "p1", resp.Projects[0].ProjectId)
	require.Len(t, resp.Projects[0].Meters, 2)
	require.Equal(t, "p2", resp.Projects[1].ProjectId)
}

func TestGetOrganizationUsage_RejectsInvalidRequests(t *testing.T) {
	cases := map[string]func(*meteringv1.GetOrganizationUsageRequest){
		"missing organization": func(r *meteringv1.GetOrganizationUsageRequest) { r.OrganizationId = "" },
		"missing range":        func(r *meteringv1.GetOrganizationUsageRequest) { r.StartTime = nil },
		"end before start":     func(r *meteringv1.GetOrganizationUsageRequest) { r.EndTime = octDay(1); r.StartTime = octDay(5) },
		"range over 400 days": func(r *meteringv1.GetOrganizationUsageRequest) {
			r.EndTime = timestamppb.New(time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC))
		},
		"unknown meter": func(r *meteringv1.GetOrganizationUsageRequest) { r.Meters = []string{"nope"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newPlatformFixture(t)
			msg := orgUsageRequest()
			mutate(msg)

			// Act
			_, err := f.client.GetOrganizationUsage(connecttest.ClientRequest(context.Background(), operatorReq(msg)))

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, f.daily.calls)
		})
	}
}

func TestListUsageAcrossProjects_PagesWithAnOpaqueTokenAndFlagsMissingQuantity(t *testing.T) {
	// Arrange
	f := newPlatformFixture(t)
	f.daily.top = []meteringrepo.ProjectMeterTotal{
		{ProjectID: "p1", OrganizationID: "o1", Unit: "core_seconds", Quantity: dec("30")},
		{ProjectID: "p2", OrganizationID: "o1", Unit: "core_seconds", Quantity: dec("20")},
		{ProjectID: "p3", OrganizationID: "o2", Unit: "core_seconds", Quantity: nil, IncompleteHours: 24},
	}
	list := func(token string) *meteringv1.ListUsageAcrossProjectsResponse {
		resp, err := f.client.ListUsageAcrossProjects(connecttest.ClientRequest(context.Background(), operatorReq(
			&meteringv1.ListUsageAcrossProjectsRequest{Meter: "compute_cpu", StartTime: octDay(1), EndTime: octDay(8), PageSize: 2, PageToken: token})))
		require.NoError(t, err)
		return resp
	}

	// Act
	first := list("")
	second := list(first.NextPageToken)

	// Assert
	require.Equal(t, "core_seconds", first.Unit)
	require.Len(t, first.Projects, 2)
	require.Equal(t, "p1", first.Projects[0].ProjectId)
	require.Equal(t, "30", first.Projects[0].GetQuantity())
	require.NotEmpty(t, first.NextPageToken)
	require.Len(t, second.Projects, 1)
	require.Equal(t, "p3", second.Projects[0].ProjectId)
	require.Nil(t, second.Projects[0].Quantity)
	require.Empty(t, second.NextPageToken)
	require.Equal(t, 2, f.daily.gotOffset)
	require.Equal(t, 3, f.daily.gotLimit, "one extra row tells whether another page exists")
}

func TestListUsageAcrossProjects_RejectsUnknownMeterAndBadToken(t *testing.T) {
	cases := map[string]*meteringv1.ListUsageAcrossProjectsRequest{
		"missing meter":  {StartTime: octDay(1), EndTime: octDay(8)},
		"unknown meter":  {Meter: "nope", StartTime: octDay(1), EndTime: octDay(8)},
		"bad token":      {Meter: "compute_cpu", StartTime: octDay(1), EndTime: octDay(8), PageToken: "!!!"},
		"negative token": {Meter: "compute_cpu", StartTime: octDay(1), EndTime: octDay(8), PageToken: "LTU"}, // base64url("-5")
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newPlatformFixture(t)

			// Act
			_, err := f.client.ListUsageAcrossProjects(connecttest.ClientRequest(context.Background(), operatorReq(msg)))

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, f.daily.calls)
		})
	}
}

func collectExport(t *testing.T, f *platformFixture, msg *meteringv1.ExportUsageRequest) ([]*meteringv1.ExportUsageResponse, error) {
	t.Helper()
	stream, err := f.client.ExportUsage(connecttest.ClientRequest(context.Background(), operatorReq(msg)))
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var out []*meteringv1.ExportUsageResponse
	var streamErr error
	for {
		msg, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
		out = append(out, msg)
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}
	return out, streamErr
}

func exportRows(n int) []meteringrepo.ExportRow {
	rows := make([]meteringrepo.ExportRow, n)
	for i := range rows {
		rows[i] = meteringrepo.ExportRow{
			ProjectID: "p" + strconv.Itoa(i), ClusterID: "c1", Service: "application", Meter: "compute_cpu",
			Period: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), OrganizationID: "org-1",
			Quantity: dec("1"), Unit: "core_seconds", Complete: true,
		}
	}
	return rows
}

func TestExportUsage_StreamsEveryRowInBatchesAndRecordsOneAuditEvent(t *testing.T) {
	// Arrange
	f := newPlatformFixture(t)
	f.daily.exported = exportRows(5)
	msg := exportRequest()
	msg.OrganizationId = "org-1"

	// Act
	msgs, err := collectExport(t, f, msg)

	// Assert
	require.NoError(t, err)
	require.Len(t, msgs, 3, "5 rows in batches of 2")
	var projects []string
	for _, m := range msgs {
		for _, r := range m.Records {
			projects = append(projects, r.ProjectId)
		}
	}
	require.Equal(t, []string{"p0", "p1", "p2", "p3", "p4"}, projects)
	require.Equal(t, "1", *msgs[0].Records[0].Quantity)
	require.Equal(t, "org-1", f.daily.gotFilter.OrganizationID)
	require.Zero(t, f.hourly.calls)
	require.Len(t, f.audit.Events, 1)
	ev := f.audit.Events[0]
	require.Equal(t, "metering.usage.export", ev.Action)
	require.Equal(t, auditlog.ActorOperator, ev.ActorType)
	require.Equal(t, "op-1", ev.ActorID)
	require.Equal(t, auditlog.OutcomeSuccess, ev.Outcome)
	require.Equal(t, "00000000-0000-0000-0000-000000000000", ev.ProjectID, "platform-scope event")
	require.Contains(t, ev.Metadata, "monthly reconciliation")
	require.Contains(t, ev.Metadata, "org-1")
}

func TestExportUsage_HourlyReadsTheHourlyStore(t *testing.T) {
	// Arrange
	f := newPlatformFixture(t)
	f.hourly.exported = exportRows(1)
	msg := exportRequest()
	msg.Granularity = meteringv1.Granularity_GRANULARITY_HOUR
	msg.EndTime = octDay(3)

	// Act
	msgs, err := collectExport(t, f, msg)

	// Assert
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Zero(t, f.daily.calls)
}

func TestExportUsage_RejectsInvalidRequestsWithoutReadingOrAuditing(t *testing.T) {
	cases := map[string]func(*meteringv1.ExportUsageRequest){
		"blank reason":      func(r *meteringv1.ExportUsageRequest) { r.Reason = "  " },
		"month granularity": func(r *meteringv1.ExportUsageRequest) { r.Granularity = meteringv1.Granularity_GRANULARITY_MONTH },
		"unspecified":       func(r *meteringv1.ExportUsageRequest) { r.Granularity = meteringv1.Granularity_GRANULARITY_UNSPECIFIED },
		"missing range":     func(r *meteringv1.ExportUsageRequest) { r.EndTime = nil },
		"hour range over 31 days": func(r *meteringv1.ExportUsageRequest) {
			r.Granularity = meteringv1.Granularity_GRANULARITY_HOUR
			r.EndTime = timestamppb.New(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newPlatformFixture(t)
			msg := exportRequest()
			mutate(msg)

			// Act
			_, err := collectExport(t, f, msg)

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, f.daily.calls+f.hourly.calls)
			require.Empty(t, f.audit.Events)
		})
	}
}

func TestGetCollectorStatus_SummarisesEachSourceOverTheLastSevenDays(t *testing.T) {
	// Arrange
	f := newPlatformFixture(t)
	h := func(hour int) time.Time { return time.Date(2026, 10, 23, hour, 0, 0, 0, time.UTC) }
	f.runs.runs = []meteringrepo.CollectorRun{
		{Source: "compute", PeriodStart: h(8), Status: meteringrepo.RunOK},
		{Source: "compute", PeriodStart: h(9), Status: meteringrepo.RunFailed, LastError: "old error"},
		{Source: "compute", PeriodStart: h(10), Status: meteringrepo.RunOK},
		{Source: "compute", PeriodStart: h(11), Status: meteringrepo.RunFailed, LastError: "prometheus unreachable"},
		{Source: "compute/cluster:c2", PeriodStart: h(11), Status: meteringrepo.RunGap},
		{Source: "rollup:daily", PeriodStart: time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC), Status: meteringrepo.RunOK},
		{Source: "build", PeriodStart: h(11), Status: meteringrepo.RunFailed, LastError: "x"},
	}

	// Act
	resp, err := f.client.GetCollectorStatus(connecttest.ClientRequest(context.Background(), operatorReq(&meteringv1.GetCollectorStatusRequest{})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, platformNow.Add(-7*24*time.Hour).Truncate(time.Hour), f.runs.gotSince)
	got := map[string]*meteringv1.CollectorSourceStatus{}
	var order []string
	for _, s := range resp.Sources {
		got[s.Source] = s
		order = append(order, s.Source)
	}
	require.Equal(t, []string{"build", "compute", "compute/cluster:c2", "rollup:daily"}, order)
	compute := got["compute"]
	require.Equal(t, h(10), compute.LastOkPeriodStartTime.AsTime())
	require.Equal(t, int64((90 * time.Minute).Seconds()), compute.GetLagSeconds(), "lag = now - end of the last ok hour (11:00)")
	require.Len(t, compute.FailedPeriodStartTimes, 2)
	require.Equal(t, "prometheus unreachable", compute.LastError, "the newest failure's error")
	require.Nil(t, got["build"].LastOkPeriodStartTime)
	require.Nil(t, got["build"].LagSeconds, "no ok period means no lag to report")
	require.Equal(t, int32(1), got["compute/cluster:c2"].GapPeriods)
	require.Equal(t, int64((12*time.Hour + 30*time.Minute).Seconds()), got["rollup:daily"].GetLagSeconds(), "a daily period ends 24h after it starts")
}
