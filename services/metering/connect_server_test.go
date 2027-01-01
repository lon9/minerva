package metering_test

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

	"github.com/lon9/minerva/pkg/authztest"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/metering"
)

const testProject = "proj-1"

// fakeUsage records the queries the Connect handler forwards.
type fakeUsage struct {
	result metering.UsageResult
	err    error
	calls  int
	got    metering.UsageQuery
}

func (f *fakeUsage) GetProjectUsage(_ context.Context, q metering.UsageQuery) (metering.UsageResult, error) {
	f.calls++
	f.got = q
	return f.result, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func usageRequest() *meteringv1.GetProjectUsageRequest {
	return &meteringv1.GetProjectUsageRequest{
		ProjectId:   testProject,
		StartTime:   timestamppb.New(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)),
		EndTime:     timestamppb.New(time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)),
		Granularity: meteringv1.Granularity_GRANULARITY_HOUR,
	}
}

// TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService is the
// first test on purpose: several services once shipped RPCs with no check at all.
func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		call func(*metering.Server) error
	}{
		{"GetProjectUsage", func(s *metering.Server) error {
			_, err := s.GetProjectUsage(connecttest.WithRequest(t, ctx, withCaller(usageRequest())))
			return err
		}},
		{"ListMeters", func(s *metering.Server) error {
			_, err := s.ListMeters(connecttest.WithRequest(t, ctx, withCaller(&meteringv1.ListMetersRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name+" is denied without the permission", func(t *testing.T) {
			// Arrange
			usage := &fakeUsage{}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(metering.NewServer(usage, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, usage.calls, "the query must not run for a caller without the permission")
			require.Equal(t, "metering.usage.read", authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID, "authorisation is on the request's project_id")
		})
		t.Run(tc.name+" is denied when the permission check itself fails", func(t *testing.T) {
			// Arrange: fail closed when IAM Authz is unreachable.
			usage := &fakeUsage{}
			authz := &authztest.FakePermissionChecker{Err: errors.New("iam down")}

			// Act
			err := tc.call(metering.NewServer(usage, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, usage.calls)
		})
	}
}

func TestServer_RequestsWithoutACallerAreUnauthenticated(t *testing.T) {
	// Arrange: no ForwardAuth headers.
	usage := &fakeUsage{}
	s := metering.NewServer(usage, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetProjectUsage(connecttest.WithRequest(t, context.Background(), usageRequest()))

	// Assert
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	require.Zero(t, usage.calls)
}

func TestServer_GetProjectUsage_ForwardsTheRequestAndConvertsTheSeries(t *testing.T) {
	// Arrange
	start := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)
	qty := decimal.RequireFromString("3600.5")
	usage := &fakeUsage{result: metering.UsageResult{
		IncompletePeriods: 1,
		Series: []metering.UsageSeries{{
			Meter: "compute_cpu", Service: "application", Unit: "core_seconds",
			Points: []metering.UsagePoint{
				{Start: start, Quantity: &qty, Complete: true},
				{Start: start.Add(time.Hour), Quantity: nil, Complete: false},
			},
		}},
	}}
	s := metering.NewServer(usage, authztest.NewAllowAllPermissionChecker())
	in := usageRequest()
	in.Meters = []string{"compute_cpu"}
	in.Services = []string{"application"}
	in.GroupBy = meteringv1.GroupBy_GROUP_BY_SERVICE

	// Act
	resp, err := s.GetProjectUsage(connecttest.WithRequest(t, context.Background(), withCaller(in)))

	// Assert
	require.NoError(t, err)
	require.Equal(t, metering.UsageQuery{
		ProjectID: testProject, Start: in.StartTime.AsTime(), End: in.EndTime.AsTime(),
		Granularity: metering.GranularityHour, Meters: []string{"compute_cpu"},
		GroupBy: metering.GroupByService, Services: []string{"application"},
	}, usage.got)
	require.EqualValues(t, 1, resp.GetIncompletePeriods())
	require.Len(t, resp.GetSeries(), 1)
	series := resp.GetSeries()[0]
	require.Equal(t, "compute_cpu", series.GetMeter())
	require.Equal(t, "application", series.GetService())
	require.Equal(t, "core_seconds", series.GetUnit())
	require.Len(t, series.GetPoints(), 2)
	require.Equal(t, "3600.5", series.GetPoints()[0].GetQuantity())
	require.True(t, series.GetPoints()[0].GetComplete())
	require.True(t, series.GetPoints()[0].GetStartTime().AsTime().Equal(start))
	require.Nil(t, series.GetPoints()[1].Quantity, "a point with no complete part carries no quantity, not 0")
	require.False(t, series.GetPoints()[1].GetComplete())
}

func TestServer_GetProjectUsage_RejectsUnspecifiedGranularityAndMissingTimes(t *testing.T) {
	cases := map[string]func(*meteringv1.GetProjectUsageRequest){
		"unspecified granularity": func(r *meteringv1.GetProjectUsageRequest) {
			r.Granularity = meteringv1.Granularity_GRANULARITY_UNSPECIFIED
		},
		"missing start": func(r *meteringv1.GetProjectUsageRequest) { r.StartTime = nil },
		"missing end":   func(r *meteringv1.GetProjectUsageRequest) { r.EndTime = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			usage := &fakeUsage{}
			s := metering.NewServer(usage, authztest.NewAllowAllPermissionChecker())
			in := usageRequest()
			mutate(in)

			// Act
			_, err := s.GetProjectUsage(connecttest.WithRequest(t, context.Background(), withCaller(in)))

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, usage.calls)
		})
	}
}

func TestServer_GetProjectUsage_MapsQueryErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"invalid argument", metering.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"anything else is internal and hidden", errors.New("pq: password authentication failed"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := metering.NewServer(&fakeUsage{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetProjectUsage(connecttest.WithRequest(t, context.Background(), withCaller(usageRequest())))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
			require.NotContains(t, err.Error(), "password")
		})
	}
}

func TestServer_ListMeters_ReturnsTheCatalog(t *testing.T) {
	// Arrange
	s := metering.NewServer(&fakeUsage{}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListMeters(connecttest.WithRequest(t, context.Background(), withCaller(&meteringv1.ListMetersRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	got := map[string]*meteringv1.Meter{}
	for _, m := range resp.GetMeters() {
		got[m.GetName()] = m
	}
	require.Len(t, got, len(metering.Meters()))
	require.Equal(t, "core_seconds", got["compute_cpu"].GetUnit())
	require.Empty(t, got["compute_cpu"].GetService(), "compute reports its service per value")
	require.Equal(t, "registry", got["registry_storage"].GetService())
}
