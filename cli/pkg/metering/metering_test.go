package metering_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

type fakeServer struct {
	meteringv1.UnimplementedMeteringServiceServer

	gotUsageReq  *meteringv1.GetProjectUsageRequest
	gotMetersReq *meteringv1.ListMetersRequest
	gotOrgReq    *meteringv1.GetOrganizationProjectUsageRequest
	usage        *meteringv1.GetProjectUsageResponse
}

func (f *fakeServer) GetProjectUsage(_ context.Context, req *meteringv1.GetProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
	f.gotUsageReq = req
	return f.usage, nil
}

func (f *fakeServer) GetOrganizationProjectUsage(_ context.Context, req *meteringv1.GetOrganizationProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
	f.gotOrgReq = req
	return f.usage, nil
}

func (f *fakeServer) ListMeters(_ context.Context, req *meteringv1.ListMetersRequest) (*meteringv1.ListMetersResponse, error) {
	f.gotMetersReq = req
	return &meteringv1.ListMetersResponse{Meters: []*meteringv1.Meter{
		{Name: "compute_cpu", Unit: "core_seconds"},
		{Name: "build", Unit: "seconds", Service: "build"},
	}}, nil
}

var day1 = timestamppb.New(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))

func usageFixture() *meteringv1.GetProjectUsageResponse {
	return &meteringv1.GetProjectUsageResponse{
		IncompletePeriods: 1,
		Series: []*meteringv1.UsageSeries{
			{Meter: "compute_cpu", Service: "application", Unit: "core_seconds", Points: []*meteringv1.UsagePoint{
				{StartTime: day1, Quantity: new("7200"), Complete: true},
			}},
			{Meter: "compute_memory", Unit: "byte_seconds", Points: []*meteringv1.UsagePoint{
				{StartTime: day1, Quantity: new("3865470566400000"), Complete: true}, // 1000 * (2^30 B * 3600 s) = 1000 GiB-hours
			}},
			{Meter: "build", Unit: "seconds", Points: []*meteringv1.UsagePoint{
				{StartTime: day1, Quantity: new("90"), Complete: true},
				{StartTime: timestamppb.New(day1.AsTime().Add(24 * time.Hour)), Complete: false},
			}},
		},
	}
}

func TestUsageGet_SendsRequestFromFlags(t *testing.T) {
	// Arrange
	fake := &fakeServer{usage: usageFixture()}
	f, stdout := newTestFactory(t, fake)
	before := time.Now()

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--project", "proj-1", "--since", "3d",
		"--granularity", "hour", "--group-by", "service", "--meter", "compute_cpu", "--service", "application")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	r := fake.gotUsageReq
	if r.ProjectId != "proj-1" || r.Granularity != meteringv1.Granularity_GRANULARITY_HOUR ||
		r.GroupBy != meteringv1.GroupBy_GROUP_BY_SERVICE ||
		len(r.Meters) != 1 || r.Meters[0] != "compute_cpu" ||
		len(r.Services) != 1 || r.Services[0] != "application" {
		t.Errorf("request = %v", r)
	}
	if d := r.EndTime.AsTime().Sub(r.StartTime.AsTime()); d != 72*time.Hour {
		t.Errorf("range = %v, want 72h (--since 3d)", d)
	}
	if d := r.EndTime.AsTime().Sub(before).Abs(); d > time.Minute {
		t.Errorf("end = %v, want about now", r.EndTime.AsTime())
	}
}

func TestUsageGet_DefaultsToDailyLastSevenDays(t *testing.T) {
	// Arrange
	fake := &fakeServer{usage: usageFixture()}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	r := fake.gotUsageReq
	if r.Granularity != meteringv1.Granularity_GRANULARITY_DAY {
		t.Errorf("granularity = %v, want DAY", r.Granularity)
	}
	if d := r.EndTime.AsTime().Sub(r.StartTime.AsTime()); d != 7*24*time.Hour {
		t.Errorf("range = %v, want 7d", d)
	}
}

func TestUsageGet_TablePrintsBaseAndConvertedQuantities(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{usage: usageFixture()})

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"PERIOD", "METER", "QUANTITY", "UNIT", "DISPLAY",
		"2026-10-01T00:00:00Z", "compute_cpu", "7200", "core_seconds", "2.000 core-hours",
		"compute_memory", "1000.000 GiB-hours",
		"build", "90", "seconds", "1.500 minutes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestUsageGet_MarksMissingQuantityAndNotesIncompletePeriods(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{usage: usageFixture()})

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	var missing string
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "2026-10-02") {
			missing = line
		}
	}
	if !strings.Contains(missing, "missing") {
		t.Errorf("point without quantity must be marked missing, not 0: %q", missing)
	}
	if !strings.Contains(out, "1 period") || !strings.Contains(out, "allocat") {
		t.Errorf("output must note incomplete periods and that quantities are allocation integrals:\n%s", out)
	}
}

func TestUsageGet_TableShowsServiceColumnOnlyWhenGrouped(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{usage: usageFixture()})

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--project", "proj-1", "--group-by", "service")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "SERVICE") || !strings.Contains(stdout.String(), "application") {
		t.Errorf("grouped output must include the service column:\n%s", stdout.String())
	}
}

func TestUsageGet_JSONKeepsBaseQuantityAndNullForMissing(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{usage: usageFixture()})

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--project", "proj-1", "-o", "json")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{`"quantity": "7200"`, `"unit": "core_seconds"`, `"complete": false`, `"quantity": null`} {
		if !strings.Contains(out, want) {
			t.Errorf("json missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "allocat") {
		t.Errorf("json output must not carry the human note:\n%s", out)
	}
}

func TestUsageGet_RejectsUnknownGranularityAndGroupBy(t *testing.T) {
	for name, args := range map[string][]string{
		"granularity": {"--granularity", "week"},
		"group-by":    {"--group-by", "meter"},
		"since":       {"--since", "soon"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeServer{usage: usageFixture()}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execUsageCommand(t, f, stdout, append([]string{"usage", "get", "--project", "proj-1"}, args...)...)

			// Assert
			if err == nil {
				t.Fatalf("want an error for invalid --%s", name)
			}
			if fake.gotUsageReq != nil {
				t.Errorf("must fail before calling the server")
			}
		})
	}
}

func TestUsageMeters_ListsMetersAndUnits(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "meters", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.gotMetersReq.ProjectId != "proj-1" {
		t.Errorf("project_id = %q", fake.gotMetersReq.ProjectId)
	}
	for _, want := range []string{"NAME", "UNIT", "compute_cpu", "core_seconds", "build", "seconds"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestUsageGet_OrganizationFlagReadsAsTheOrganizationOwner(t *testing.T) {
	// Arrange
	fake := &fakeServer{usage: usageFixture()}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execUsageCommand(t, f, stdout, "usage", "get", "--organization", "org-1", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotUsageReq != nil {
		t.Errorf("GetProjectUsage was called: %v", fake.gotUsageReq)
	}
	if r := fake.gotOrgReq; r == nil || r.OrganizationId != "org-1" || r.ProjectId != "proj-1" {
		t.Errorf("request = %v", r)
	}
}
