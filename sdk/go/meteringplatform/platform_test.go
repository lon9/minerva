package meteringplatform_test

import (
	"context"
	"io"
	"testing"
	"time"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

type mockServer struct {
	meteringv1.UnimplementedMeteringPlatformAdminServiceServer
	orgUsage     func(*meteringv1.GetOrganizationUsageRequest) (*meteringv1.GetOrganizationUsageResponse, error)
	listAcross   func(*meteringv1.ListUsageAcrossProjectsRequest) (*meteringv1.ListUsageAcrossProjectsResponse, error)
	export       func(*meteringv1.ExportUsageRequest) []*meteringv1.ExportUsageResponse
	collectorSts func(*meteringv1.GetCollectorStatusRequest) (*meteringv1.GetCollectorStatusResponse, error)
}

func (m *mockServer) GetOrganizationUsage(_ context.Context, r *meteringv1.GetOrganizationUsageRequest) (*meteringv1.GetOrganizationUsageResponse, error) {
	return m.orgUsage(r)
}

func (m *mockServer) ListUsageAcrossProjects(_ context.Context, r *meteringv1.ListUsageAcrossProjectsRequest) (*meteringv1.ListUsageAcrossProjectsResponse, error) {
	return m.listAcross(r)
}

func (m *mockServer) GetCollectorStatus(_ context.Context, r *meteringv1.GetCollectorStatusRequest) (*meteringv1.GetCollectorStatusResponse, error) {
	return m.collectorSts(r)
}

func (m *mockServer) ExportUsage(r *meteringv1.ExportUsageRequest, stream meteringv1.MeteringPlatformAdminService_ExportUsageServer) error {
	for _, msg := range m.export(r) {
		if err := stream.Send(msg); err != nil {
			return err
		}
	}
	return nil
}

func TestGetOrganizationUsage_PassesWindowAndMetersAndReturnsTotals(t *testing.T) {
	// Arrange
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	var seen *meteringv1.GetOrganizationUsageRequest
	client := newTestClient(t, &mockServer{
		orgUsage: func(r *meteringv1.GetOrganizationUsageRequest) (*meteringv1.GetOrganizationUsageResponse, error) {
			seen = r
			return &meteringv1.GetOrganizationUsageResponse{
				Totals: []*meteringv1.MeterTotal{{Meter: "compute.cpu_seconds", Unit: "s"}},
			}, nil
		},
	})

	// Act
	resp, err := client.GetOrganizationUsage(context.Background(), "org-1", start, end, []string{"compute.cpu_seconds"})

	// Assert
	if err != nil {
		t.Fatalf("GetOrganizationUsage: %v", err)
	}
	if seen.GetOrganizationId() != "org-1" || len(seen.GetMeters()) != 1 || seen.GetMeters()[0] != "compute.cpu_seconds" {
		t.Errorf("request = %v, want org-1 with the requested meter", seen)
	}
	if !seen.GetStartTime().AsTime().Equal(start) || !seen.GetEndTime().AsTime().Equal(end) {
		t.Errorf("window = [%v, %v), want [%v, %v)", seen.GetStartTime().AsTime(), seen.GetEndTime().AsTime(), start, end)
	}
	if len(resp.GetTotals()) != 1 || resp.GetTotals()[0].GetMeter() != "compute.cpu_seconds" {
		t.Errorf("totals = %v, want the server's totals", resp.GetTotals())
	}
}

func TestListUsageAcrossProjects_FollowsPageTokens(t *testing.T) {
	// Arrange
	var pages []string
	client := newTestClient(t, &mockServer{
		listAcross: func(r *meteringv1.ListUsageAcrossProjectsRequest) (*meteringv1.ListUsageAcrossProjectsResponse, error) {
			pages = append(pages, r.GetPageToken())
			if r.GetPageToken() == "" {
				return &meteringv1.ListUsageAcrossProjectsResponse{Projects: []*meteringv1.ProjectMeterUsage{{ProjectId: "p1"}}, NextPageToken: "p2"}, nil
			}
			return &meteringv1.ListUsageAcrossProjectsResponse{Projects: []*meteringv1.ProjectMeterUsage{{ProjectId: "p2"}}}, nil
		},
	})

	// Act
	var ids []string
	for u, err := range client.ListUsageAcrossProjects(context.Background(), "compute.cpu_seconds", time.Time{}, time.Time{}) {
		if err != nil {
			t.Fatalf("ListUsageAcrossProjects: %v", err)
		}
		ids = append(ids, u.GetProjectId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "p1" || ids[1] != "p2" {
		t.Fatalf("project ids = %v, want [p1 p2]", ids)
	}
	if len(pages) != 2 || pages[1] != "p2" {
		t.Errorf("page tokens = %v, want the second request to carry p2", pages)
	}
}

func TestExportUsage_YieldsEveryStreamedRecord(t *testing.T) {
	// Arrange
	var seen *meteringv1.ExportUsageRequest
	client := newTestClient(t, &mockServer{
		export: func(r *meteringv1.ExportUsageRequest) []*meteringv1.ExportUsageResponse {
			seen = r
			return []*meteringv1.ExportUsageResponse{
				{Records: []*meteringv1.UsageRecord{{ProjectId: "p1"}, {ProjectId: "p2"}}},
				{Records: []*meteringv1.UsageRecord{{ProjectId: "p3"}}},
			}
		},
	})

	// Act
	var ids []string
	for rec, err := range client.ExportUsage(context.Background(), time.Time{}, time.Time{}, meteringv1.Granularity_GRANULARITY_DAY, "", "", "monthly invoice audit") {
		if err != nil {
			t.Fatalf("ExportUsage: %v", err)
		}
		ids = append(ids, rec.GetProjectId())
	}

	// Assert
	if len(ids) != 3 || ids[2] != "p3" {
		t.Fatalf("record project ids = %v, want [p1 p2 p3]", ids)
	}
	if seen.GetReason() != "monthly invoice audit" || seen.GetGranularity() != meteringv1.Granularity_GRANULARITY_DAY {
		t.Errorf("request = %v, want the reason and granularity passed through", seen)
	}
}

func TestExportUsage_StopsWhenConsumerBreaks(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{
		export: func(*meteringv1.ExportUsageRequest) []*meteringv1.ExportUsageResponse {
			return []*meteringv1.ExportUsageResponse{{Records: []*meteringv1.UsageRecord{{ProjectId: "p1"}, {ProjectId: "p2"}}}}
		},
	})

	// Act
	count := 0
	for _, err := range client.ExportUsage(context.Background(), time.Time{}, time.Time{}, meteringv1.Granularity_GRANULARITY_HOUR, "", "", "why") {
		if err != nil && err != io.EOF {
			t.Fatalf("ExportUsage: %v", err)
		}
		count++
		break
	}

	// Assert
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
}

func TestGetCollectorStatus_ReturnsSourcesAsServed(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{
		collectorSts: func(*meteringv1.GetCollectorStatusRequest) (*meteringv1.GetCollectorStatusResponse, error) {
			return &meteringv1.GetCollectorStatusResponse{Sources: []*meteringv1.CollectorSourceStatus{{Source: "rollup:daily", GapPeriods: 2}}}, nil
		},
	})

	// Act
	resp, err := client.GetCollectorStatus(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("GetCollectorStatus: %v", err)
	}
	if len(resp.GetSources()) != 1 || resp.GetSources()[0].GetSource() != "rollup:daily" || resp.GetSources()[0].GetGapPeriods() != 2 {
		t.Errorf("sources = %v, want the rollup:daily entry", resp.GetSources())
	}
}
