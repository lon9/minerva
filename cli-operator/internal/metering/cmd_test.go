package metering_test

import (
	"context"
	"strings"
	"testing"
	"time"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

type fakeAdmin struct {
	meteringv1.UnimplementedMeteringPlatformAdminServiceServer

	orgSeen    []*meteringv1.GetOrganizationUsageRequest
	acrossSeen []*meteringv1.ListUsageAcrossProjectsRequest
	exportSeen []*meteringv1.ExportUsageRequest
}

func (f *fakeAdmin) GetOrganizationUsage(_ context.Context, r *meteringv1.GetOrganizationUsageRequest) (*meteringv1.GetOrganizationUsageResponse, error) {
	f.orgSeen = append(f.orgSeen, r)
	return &meteringv1.GetOrganizationUsageResponse{
		Totals: []*meteringv1.MeterTotal{{Meter: "compute.cpu_seconds", Unit: "s", Quantity: new("120"), IncompleteHours: 2}},
		Projects: []*meteringv1.ProjectUsage{{ProjectId: "proj-a", Meters: []*meteringv1.MeterTotal{
			{Meter: "compute.cpu_seconds", Unit: "s", Quantity: new("100")},
		}}},
	}, nil
}

func (f *fakeAdmin) ListUsageAcrossProjects(_ context.Context, r *meteringv1.ListUsageAcrossProjectsRequest) (*meteringv1.ListUsageAcrossProjectsResponse, error) {
	f.acrossSeen = append(f.acrossSeen, r)
	return &meteringv1.ListUsageAcrossProjectsResponse{Projects: []*meteringv1.ProjectMeterUsage{
		{ProjectId: "proj-heavy", OrganizationId: "org-1", Quantity: new("900")},
		{ProjectId: "proj-none", OrganizationId: "org-1"},
	}}, nil
}

func (f *fakeAdmin) GetCollectorStatus(context.Context, *meteringv1.GetCollectorStatusRequest) (*meteringv1.GetCollectorStatusResponse, error) {
	return &meteringv1.GetCollectorStatusResponse{Sources: []*meteringv1.CollectorSourceStatus{
		{Source: "rollup:daily", LastError: "clickhouse timeout", GapPeriods: 3},
	}}, nil
}

func (f *fakeAdmin) ExportUsage(r *meteringv1.ExportUsageRequest, stream meteringv1.MeteringPlatformAdminService_ExportUsageServer) error {
	f.exportSeen = append(f.exportSeen, r)
	return stream.Send(&meteringv1.ExportUsageResponse{Records: []*meteringv1.UsageRecord{
		{ProjectId: "proj-a", Meter: "compute.cpu_seconds", Quantity: new("42"), Unit: "s", Complete: true},
	}})
}

func TestOrganizationUsage_PrintsTotalsForTheWindowInUTC(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "metering", "organization-usage", "--organization", "org-1", "--start", "2026-10-01", "--end", "2026-10-08", "--meter", "compute.cpu_seconds")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if len(admin.orgSeen) != 1 {
		t.Fatalf("GetOrganizationUsage calls = %d, want 1", len(admin.orgSeen))
	}
	got := admin.orgSeen[0]
	if got.GetOrganizationId() != "org-1" || got.GetMeters()[0] != "compute.cpu_seconds" {
		t.Errorf("request = %v, want org-1 and the meter", got)
	}
	if !got.GetStartTime().AsTime().Equal(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("start = %v, want 2026-10-01 UTC", got.GetStartTime().AsTime())
	}
	for _, want := range []string{"METER", "QUANTITY", "INCOMPLETE_HOURS", "compute.cpu_seconds", "120", "2"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestOrganizationUsage_ByProjectPrintsThePerProjectBreakdown(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "metering", "organization-usage", "--organization", "org-1", "--start", "2026-10-01", "--end", "2026-10-08", "--by-project")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(stdout.String(), "PROJECT_ID") || !strings.Contains(stdout.String(), "proj-a") || !strings.Contains(stdout.String(), "100") {
		t.Errorf("output missing the per-project breakdown:\n%s", stdout.String())
	}
}

func TestOrganizationUsage_RejectsAMalformedDate(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "metering", "organization-usage", "--organization", "org-1", "--start", "1 Oct 2026", "--end", "2026-10-08")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--start") {
		t.Fatalf("err = %v, want it to name --start", err)
	}
	if len(admin.orgSeen) != 0 {
		t.Errorf("server was called despite a malformed date")
	}
}

func TestUsageAcrossProjects_RanksProjectsAndShowsMissingQuantityAsDash(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "metering", "usage-across-projects", "--meter", "compute.cpu_seconds", "--start", "2026-10-01", "--end", "2026-10-08")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(admin.acrossSeen) == 0 || admin.acrossSeen[0].GetMeter() != "compute.cpu_seconds" {
		t.Errorf("server requests = %v, want the meter", admin.acrossSeen)
	}
	if !strings.Contains(stdout.String(), "proj-heavy") || !strings.Contains(stdout.String(), "900") {
		t.Errorf("output missing the heavy project:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "-") {
		t.Errorf("a project without a complete day should show - for its quantity:\n%s", stdout.String())
	}
}

func TestExport_RequiresAReasonBeforeCallingTheServer(t *testing.T) {
	// Arrange: every tenant's rows are read, so the reason is mandatory.
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "metering", "export", "--start", "2026-10-01", "--end", "2026-10-02", "--granularity", "day", "--reason", "  ")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "reason") {
		t.Fatalf("err = %v, want a reason error", err)
	}
	if len(admin.exportSeen) != 0 {
		t.Errorf("ExportUsage was called despite a blank reason")
	}
}

func TestExport_RejectsAnUnknownGranularity(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "metering", "export", "--start", "2026-10-01", "--end", "2026-10-02", "--granularity", "week", "--reason", "audit")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "week") {
		t.Fatalf("err = %v, want it to name the unknown granularity", err)
	}
}

func TestExport_StreamsRecordsAndSendsTheReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "metering", "export", "--start", "2026-10-01T00:00:00Z", "--end", "2026-10-02T00:00:00Z", "--granularity", "hour", "--project", "proj-a", "--reason", "monthly invoice audit")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if len(admin.exportSeen) != 1 || admin.exportSeen[0].GetReason() != "monthly invoice audit" || admin.exportSeen[0].GetProjectId() != "proj-a" {
		t.Errorf("request = %v, want the reason and project filter", admin.exportSeen)
	}
	if admin.exportSeen[0].GetGranularity() != meteringv1.Granularity_GRANULARITY_HOUR {
		t.Errorf("granularity = %v, want HOUR", admin.exportSeen[0].GetGranularity())
	}
	if !strings.Contains(stdout.String(), "proj-a") || !strings.Contains(stdout.String(), "42") {
		t.Errorf("output missing the streamed record:\n%s", stdout.String())
	}
}

func TestCollectorStatus_PrintsEachSourceWithItsGapsAndError(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "metering", "collector-status")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"SOURCE", "rollup:daily", "clickhouse timeout", "3"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}
