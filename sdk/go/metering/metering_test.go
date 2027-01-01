package metering_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/sdk/go/metering"
)

type mockServer struct {
	meteringv1.UnimplementedMeteringServiceServer
	getUsage   func(context.Context, *meteringv1.GetProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error)
	listMeters func(context.Context, *meteringv1.ListMetersRequest) (*meteringv1.ListMetersResponse, error)
}

func (m *mockServer) GetProjectUsage(ctx context.Context, req *meteringv1.GetProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
	return m.getUsage(ctx, req)
}

func (m *mockServer) ListMeters(ctx context.Context, req *meteringv1.ListMetersRequest) (*meteringv1.ListMetersResponse, error) {
	return m.listMeters(ctx, req)
}

func TestGetProjectUsage_SendsOptionsAndReturnsResponse(t *testing.T) {
	// Arrange
	var got *meteringv1.GetProjectUsageRequest
	want := &meteringv1.GetProjectUsageResponse{
		Series:            []*meteringv1.UsageSeries{{Meter: "compute_cpu", Unit: "core_seconds"}},
		IncompletePeriods: 2,
	}
	client := newTestClient(t, &mockServer{getUsage: func(_ context.Context, req *meteringv1.GetProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
		got = req
		return want, nil
	}})
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)

	// Act
	resp, err := client.GetProjectUsage(context.Background(), metering.UsageQuery{
		ProjectID:   "proj-1",
		Start:       start,
		End:         end,
		Granularity: meteringv1.Granularity_GRANULARITY_DAY,
		Meters:      []string{"compute_cpu"},
		GroupBy:     meteringv1.GroupBy_GROUP_BY_SERVICE,
		Services:    []string{"application"},
	})

	// Assert
	if err != nil {
		t.Fatalf("GetProjectUsage: %v", err)
	}
	if resp.IncompletePeriods != 2 || len(resp.Series) != 1 || resp.Series[0].Meter != "compute_cpu" {
		t.Errorf("response = %v, want %v", resp, want)
	}
	if got.ProjectId != "proj-1" || got.Granularity != meteringv1.Granularity_GRANULARITY_DAY ||
		got.GroupBy != meteringv1.GroupBy_GROUP_BY_SERVICE ||
		len(got.Meters) != 1 || got.Meters[0] != "compute_cpu" ||
		len(got.Services) != 1 || got.Services[0] != "application" {
		t.Errorf("request = %v", got)
	}
	if !got.StartTime.AsTime().Equal(start) || !got.EndTime.AsTime().Equal(end) {
		t.Errorf("range = [%v, %v), want [%v, %v)", got.StartTime.AsTime(), got.EndTime.AsTime(), start, end)
	}
}

func TestGetProjectUsage_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{getUsage: func(context.Context, *meteringv1.GetProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
		return nil, status.Error(codes.InvalidArgument, "range too long")
	}})

	// Act
	_, err := client.GetProjectUsage(context.Background(), metering.UsageQuery{ProjectID: "proj-1"})

	// Assert
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument (err=%v)", status.Code(err), err)
	}
}

func TestListMeters_SendsProjectIDAndReturnsMeters(t *testing.T) {
	// Arrange
	var got *meteringv1.ListMetersRequest
	client := newTestClient(t, &mockServer{listMeters: func(_ context.Context, req *meteringv1.ListMetersRequest) (*meteringv1.ListMetersResponse, error) {
		got = req
		return &meteringv1.ListMetersResponse{Meters: []*meteringv1.Meter{{Name: "build", Unit: "seconds", Service: "build"}}}, nil
	}})

	// Act
	meters, err := client.ListMeters(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("ListMeters: %v", err)
	}
	if got.ProjectId != "proj-1" {
		t.Errorf("project_id = %q, want proj-1", got.ProjectId)
	}
	if len(meters) != 1 || meters[0].Name != "build" {
		t.Errorf("meters = %v", meters)
	}
}
