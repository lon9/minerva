package e2e

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	meteringdbtest "github.com/lon9/minerva/db/metering/dbtest"
	"github.com/lon9/minerva/db/meteringrepo"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/iam/admin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/metering"
)

const (
	meteringProjectA = "00000000-0000-4000-8000-00000000a001"
	meteringProjectB = "00000000-0000-4000-8000-00000000b001"
	meteringReaderA  = "00000000-0000-4000-8000-0000000000a1"
	meteringStranger = "00000000-0000-4000-8000-0000000000c1"
)

// fakeUsageSource stands in for workloadobs-admin's UsageSourceService (and the Prometheus
// behind it): it answers Interval from a per-hour script and fails while down is set.
type fakeUsageSource struct {
	byHour map[time.Time]metering.IntervalUsage
	down   bool
}

func (f *fakeUsageSource) SupportedMeters(context.Context) (map[string]metering.MeterKind, error) {
	return map[string]metering.MeterKind{
		"compute_cpu": metering.MeterInterval, "compute_memory": metering.MeterInterval,
	}, nil
}

func (f *fakeUsageSource) Snapshot(context.Context, []string) (metering.Snapshot, error) {
	return metering.Snapshot{}, errors.New("not a snapshot source")
}

func (f *fakeUsageSource) Interval(_ context.Context, _ []string, start, _ time.Time) (metering.IntervalUsage, error) {
	if f.down {
		return metering.IntervalUsage{}, errors.New("prometheus unreachable")
	}
	return f.byHour[start], nil
}

type staticOrganizations map[string]string

func (s staticOrganizations) Resolve(_ context.Context, projectIDs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range projectIDs {
		if org, ok := s[id]; ok {
			out[id] = org
		}
	}
	return out, nil
}

func meteringCPU(project, service string, seconds float64) metering.IntervalValue {
	return metering.IntervalValue{
		ProjectID: project, ClusterID: "c1", Service: service, Meter: "compute_cpu",
		Quantity: seconds, Unit: "core_seconds",
	}
}

// TestMeteringUsage_CollectedUsageIsServedOnlyToHoldersOfUsageRead covers
// docs/todo/metering-service-implementation-todo.md Phase 4's e2e item: usage collected from a source
// into a real Postgres is read back through MeteringService, guarded by the real IAM Authz with
// Metering's real catalog (a Scout holds metering.usage.read; a stranger and a reader of another
// Project do not), a late source recovery within the window fills the hour in, and an hour that
// was never collected is shown as incomplete rather than as zero.
func TestMeteringUsage_CollectedUsageIsServedOnlyToHoldersOfUsageRead(t *testing.T) {
	ctx := context.Background()

	// IAM side: real Postgres + Authz with Metering's real permission catalog.
	iamPool := dbtest.NewPostgres(t)
	permRepo := repo.NewPermissionRepository(iamPool)
	roleRepo := repo.NewRoleRepository(iamPool)
	bindingRepo := repo.NewRoleBindingRepository(iamPool)
	catalog := admin.NewCatalogService(permRepo, roleRepo)
	require.NoError(t, catalog.RegisterCatalog(ctx, "metering", metering.PermissionSpecs, nil))
	scout, err := catalog.GetRoleByName(ctx, "scout")
	require.NoError(t, err)
	_, err = bindingRepo.Create(ctx, rbac.RoleBinding{
		ProjectID: meteringProjectA,
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: meteringReaderA},
		RoleID:    scout.ID,
	})
	require.NoError(t, err)
	authzSvc := iamauthz.NewService(bindingRepo, repo.NewGroupRepository(iamPool), roleRepo, permRepo,
		iamauthz.WithEffectivePermissionsCache(cache.NewEffectivePermissionsCache(dbtest.NewValkey(t))))
	authzClient := inProcessAuthz{server: iamauthz.NewGRPCServer(authzSvc)}

	// Metering side: real Postgres, the real collector, query service and server.
	pool := meteringdbtest.NewPostgres(t)
	hourly := meteringrepo.NewHourlyRepository(pool)
	daily := meteringrepo.NewDailyRepository(pool)
	runs := meteringrepo.NewCollectorRunRepository(pool)
	now := time.Date(2026, 10, 22, 12, 30, 0, 0, time.UTC)
	hour1 := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	hour2 := hour1.Add(time.Hour)
	hour3 := hour2.Add(time.Hour)
	require.NoError(t, hourly.EnsurePartitions(ctx, hour1, hour1.AddDate(0, 1, 0)))

	source := &fakeUsageSource{byHour: map[time.Time]metering.IntervalUsage{
		hour1: {Values: []metering.IntervalValue{
			meteringCPU(meteringProjectA, "application", 100), meteringCPU(meteringProjectA, "function", 40),
			meteringCPU(meteringProjectB, "application", 9999),
		}},
		hour2: {Values: []metering.IntervalValue{meteringCPU(meteringProjectA, "application", 60)}},
	}}
	collectorCfg, ok := metering.CollectorConfigFor("workloadobs", metering.DefaultLateWindow)
	require.True(t, ok)
	orgs := staticOrganizations{meteringProjectA: "org-a", meteringProjectB: "org-b"}
	collector := metering.NewCollector(collectorCfg, source, hourly, runs, orgs)

	server := metering.NewServer(metering.NewUsageService(hourly, daily), authzClient)
	query := func(user, project string, mutate func(*meteringv1.GetProjectUsageRequest)) (*meteringv1.GetProjectUsageResponse, error) {
		in := &meteringv1.GetProjectUsageRequest{
			ProjectId: project, Granularity: meteringv1.Granularity_GRANULARITY_HOUR,
			StartTime: timestamppb.New(hour1), EndTime: timestamppb.New(hour3.Add(time.Hour)),
		}
		if mutate != nil {
			mutate(in)
		}
		req := in
		ctx, info := connect.NewClientContext(ctx)
		info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
		info.RequestHeader().Set(forwardauth.HeaderPrincipalID, user)
		resp, err := server.GetProjectUsage(connecttest.WithRequest(t, ctx, req))
		if err != nil {
			return nil, err
		}
		return resp, nil
	}

	// Act: hour 1 collects at once; hour 2 first fails (the source is down) and is filled in when
	// the source recovers inside the late window.
	require.NoError(t, collector.CollectHour(ctx, hour1, now))
	source.down = true
	require.Error(t, collector.CollectHour(ctx, hour2, now))
	source.down = false
	require.NoError(t, collector.CollectHour(ctx, hour2, now.Add(time.Minute)))

	// Assert: the reader of Project A sees A's usage only, summed per hour.
	got, err := query(meteringReaderA, meteringProjectA, nil)
	require.NoError(t, err)
	require.Len(t, got.GetSeries(), 1)
	require.Equal(t, "core_seconds", got.GetSeries()[0].GetUnit())
	points := got.GetSeries()[0].GetPoints()
	require.Len(t, points, 2, "hour 3 was never collected, so it has no point (not a zero)")
	require.True(t, decimal.RequireFromString(points[0].GetQuantity()).Equal(decimal.NewFromInt(140)), "application + function of hour 1; B's 9999 is not included")
	require.True(t, points[0].GetComplete())
	require.True(t, decimal.RequireFromString(points[1].GetQuantity()).Equal(decimal.NewFromInt(60)), "hour 2 was filled in after the source recovered")
	require.Zero(t, got.GetIncompletePeriods())

	// The breakdown by service adds up to the total.
	split, err := query(meteringReaderA, meteringProjectA, func(r *meteringv1.GetProjectUsageRequest) {
		r.GroupBy = meteringv1.GroupBy_GROUP_BY_SERVICE
	})
	require.NoError(t, err)
	byService := map[string]decimal.Decimal{}
	for _, s := range split.GetSeries() {
		for _, p := range s.GetPoints() {
			if p.GetStartTime().AsTime().Equal(hour1) {
				byService[s.GetService()] = decimal.RequireFromString(p.GetQuantity())
			}
		}
	}
	require.True(t, byService["application"].Add(byService["function"]).Equal(decimal.NewFromInt(140)))

	// Authorisation: a stranger and a reader of another Project get nothing, and Project B's
	// usage is not reachable through Project A's permission.
	_, err = query(meteringStranger, meteringProjectA, nil)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = query(meteringReaderA, meteringProjectB, nil)
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	listReq := &meteringv1.ListMetersRequest{ProjectId: meteringProjectB}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, meteringReaderA)
	_, err = server.ListMeters(connecttest.WithRequest(t, ctx, listReq))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))

	// An hour the source never answered, past the late window, closes as a gap: it is shown as
	// incomplete with no quantity, never as zero.
	source.down = true
	require.NoError(t, collector.Sync(ctx, now.Add(4*time.Hour), 8*time.Hour))
	gapped, err := query(meteringReaderA, meteringProjectA, nil)
	require.NoError(t, err)
	gappedPoints := gapped.GetSeries()[0].GetPoints()
	require.Len(t, gappedPoints, 3)
	require.True(t, gappedPoints[2].GetStartTime().AsTime().Equal(hour3))
	require.False(t, gappedPoints[2].GetComplete())
	require.Nil(t, gappedPoints[2].Quantity)
	require.EqualValues(t, 1, gapped.GetIncompletePeriods())
}
