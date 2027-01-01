package usagesource_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/usagesource"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeBackend struct {
	snapshotCalls, intervalCalls int
	gotMeters                    []string
	gotStart, gotEnd             time.Time
}

func (f *fakeBackend) SupportedMeters() []*meteringv1.SupportedMeter {
	return []*meteringv1.SupportedMeter{
		{Meter: "registry_storage", Kind: meteringv1.MeterKind_METER_KIND_SNAPSHOT},
		{Meter: "build", Kind: meteringv1.MeterKind_METER_KIND_INTERVAL},
	}
}

func (f *fakeBackend) Snapshot(_ context.Context, meters []string, _ int, _ string) (*meteringv1.GetSnapshotResponse, error) {
	f.snapshotCalls++
	f.gotMeters = meters
	return &meteringv1.GetSnapshotResponse{
		Values:      []*meteringv1.SnapshotValue{{ProjectId: "p1", Meter: meters[0], Value: 42, Unit: "bytes"}},
		MeasureTime: timestamppb.New(time.Unix(1_700_000_000, 0)),
	}, nil
}

func (f *fakeBackend) Interval(_ context.Context, meters []string, start, end time.Time, _ int, _ string) (*meteringv1.GetIntervalUsageResponse, error) {
	f.intervalCalls++
	f.gotMeters, f.gotStart, f.gotEnd = meters, start, end
	return &meteringv1.GetIntervalUsageResponse{
		Values: []*meteringv1.IntervalValue{{ProjectId: "p1", Service: "build", Meter: meters[0], Quantity: 60, Unit: "seconds"}},
	}, nil
}

type caller struct {
	name    string
	setup   func(h interface{ Set(string, string) })
	allowed bool
}

// callers lists every kind of caller; only the trusted system service named
// "metering" may pass.
var callers = []caller{
	{name: "unauthenticated", setup: func(interface{ Set(string, string) }) {}},
	{name: "tenant user", setup: func(h interface{ Set(string, string) }) {
		h.Set(forwardauth.HeaderPrincipalType, "user")
		h.Set(forwardauth.HeaderPrincipalID, "u1")
	}},
	{name: "operator", setup: func(h interface{ Set(string, string) }) {
		h.Set(forwardauth.HeaderPrincipalType, "user")
		h.Set(forwardauth.HeaderPrincipalID, "u1")
		h.Set(forwardauth.HeaderPrincipalOperator, "true")
	}},
	{name: "tenant service account naming itself metering", setup: func(h interface{ Set(string, string) }) {
		h.Set(forwardauth.HeaderPrincipalType, "service_account")
		h.Set(forwardauth.HeaderPrincipalID, "sa-1")
		h.Set(forwardauth.HeaderPrincipalServiceName, "metering")
	}},
	{name: "other trusted system service", setup: func(h interface{ Set(string, string) }) {
		h.Set(forwardauth.HeaderPrincipalType, "service_account")
		h.Set(forwardauth.HeaderPrincipalID, "sa-1")
		h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		h.Set(forwardauth.HeaderPrincipalServiceName, "audit")
	}},
	{name: "metering", allowed: true, setup: func(h interface{ Set(string, string) }) {
		h.Set(forwardauth.HeaderPrincipalType, "service_account")
		h.Set(forwardauth.HeaderPrincipalID, "sa-1")
		h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
		h.Set(forwardauth.HeaderPrincipalServiceName, "metering")
	}},
}

func newReq[T any](msg *T, c caller) *T {
	req := msg
	c.setup(connecttest.Header(req))
	return req
}

func TestServer_rejectsEveryoneButMetering(t *testing.T) {
	for _, c := range callers {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			backend := &fakeBackend{}
			srv := usagesource.NewServer(backend)
			now := time.Unix(1_700_000_000, 0)
			rpcs := map[string]func() error{
				"ListSupportedMeters": func() error {
					_, err := srv.ListSupportedMeters(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.ListSupportedMetersRequest{}, c)))
					return err
				},
				"GetSnapshot": func() error {
					_, err := srv.GetSnapshot(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.GetSnapshotRequest{Meters: []string{"registry_storage"}}, c)))
					return err
				},
				"GetIntervalUsage": func() error {
					_, err := srv.GetIntervalUsage(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.GetIntervalUsageRequest{
						Meters: []string{"build"}, StartTime: timestamppb.New(now), EndTime: timestamppb.New(now.Add(time.Hour)),
					}, c)))
					return err
				},
			}

			for rpc, call := range rpcs {
				// Act
				err := call()

				// Assert
				if c.allowed {
					require.NoError(t, err, rpc)
					continue
				}
				require.Error(t, err, rpc)
				require.Contains(t, []connect.Code{connect.CodePermissionDenied, connect.CodeUnauthenticated}, connect.CodeOf(err), rpc)
			}
			if !c.allowed {
				require.Zero(t, backend.snapshotCalls+backend.intervalCalls, "a rejected caller must never reach the backend")
			}
		})
	}
}

func meteringCaller() caller { return callers[len(callers)-1] }

func TestServer_GetSnapshot_validatesMeters(t *testing.T) {
	cases := []struct {
		name   string
		meters []string
	}{
		{"no meters", nil},
		{"unsupported meter", []string{"nope"}},
		{"interval meter asked for a snapshot", []string{"build"}},
		{"one of two is unsupported", []string{"registry_storage", "nope"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			backend := &fakeBackend{}
			srv := usagesource.NewServer(backend)

			// Act
			_, err := srv.GetSnapshot(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.GetSnapshotRequest{Meters: tc.meters}, meteringCaller())))

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, backend.snapshotCalls)
		})
	}
}

func TestServer_GetIntervalUsage_validatesMetersAndPeriod(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name       string
		meters     []string
		start, end *timestamppb.Timestamp
	}{
		{"no meters", nil, timestamppb.New(now), timestamppb.New(now.Add(time.Hour))},
		{"snapshot meter asked for an interval", []string{"registry_storage"}, timestamppb.New(now), timestamppb.New(now.Add(time.Hour))},
		{"missing start", []string{"build"}, nil, timestamppb.New(now)},
		{"missing end", []string{"build"}, timestamppb.New(now), nil},
		{"empty period", []string{"build"}, timestamppb.New(now), timestamppb.New(now)},
		{"reversed period", []string{"build"}, timestamppb.New(now.Add(time.Hour)), timestamppb.New(now)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			backend := &fakeBackend{}
			srv := usagesource.NewServer(backend)

			// Act
			_, err := srv.GetIntervalUsage(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.GetIntervalUsageRequest{
				Meters: tc.meters, StartTime: tc.start, EndTime: tc.end,
			}, meteringCaller())))

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, backend.intervalCalls)
		})
	}
}

func TestServer_forwardsValidRequestsToTheBackend(t *testing.T) {
	// Arrange
	backend := &fakeBackend{}
	srv := usagesource.NewServer(backend)
	start := time.Unix(1_700_000_000, 0).UTC()

	// Act
	resp, err := srv.GetIntervalUsage(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.GetIntervalUsageRequest{
		Meters: []string{"build"}, StartTime: timestamppb.New(start), EndTime: timestamppb.New(start.Add(time.Hour)),
	}, meteringCaller())))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"build"}, backend.gotMeters)
	require.True(t, start.Equal(backend.gotStart))
	require.True(t, start.Add(time.Hour).Equal(backend.gotEnd))
	require.Len(t, resp.GetValues(), 1)
}

func TestServer_ListSupportedMeters_returnsTheBackendsDeclaration(t *testing.T) {
	// Arrange
	srv := usagesource.NewServer(&fakeBackend{})

	// Act
	resp, err := srv.ListSupportedMeters(connecttest.WithRequest(t, context.Background(), newReq(&meteringv1.ListSupportedMetersRequest{}, meteringCaller())))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetMeters(), 2)
}
