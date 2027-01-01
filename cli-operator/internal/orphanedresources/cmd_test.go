package orphanedresources_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type fakeAdmin struct {
	applicationv1.UnimplementedApplicationPlatformAdminServiceServer

	resp *applicationv1.ListOrphanedResourcesResponse
	err  error
}

func (f *fakeAdmin) ListOrphanedResources(context.Context, *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error) {
	return f.resp, f.err
}

func sampleResponse() *applicationv1.ListOrphanedResourcesResponse {
	return &applicationv1.ListOrphanedResourcesResponse{
		Resources: []*applicationv1.OrphanedResource{
			{Kind: "Application", Name: "web-1", Namespace: "env-e-1", ClusterId: "west", ProjectId: "p-gone", EnvironmentId: "e-1", ProjectMissing: true, CreateTime: timestamppb.New(mustTime("2026-10-04T18:00:00Z"))},
			{Kind: "Build", Name: "build-1", Namespace: "env-e-1", ClusterId: "west", ProjectId: "p-gone", EnvironmentId: "e-gone", ProjectMissing: true, EnvironmentMissing: true},
		},
		Counts: []*applicationv1.OrphanKindCount{{Kind: "Application", Count: 1}, {Kind: "Build", Count: 1}, {Kind: "Job", Count: 0}},
	}
}

func TestList_PrintsEachOrphanWithWhereItLivesAndWhatIsMissing(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{resp: sampleResponse()})

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{"KIND", "NAME", "CLUSTER", "NAMESPACE", "PROJECT_ID", "ENVIRONMENT_ID", "MISSING", "CREATED_AT",
		"web-1", "west", "env-e-1", "p-gone", "2026-10-04T18:00:00Z", "project", "project,environment"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestList_KindFlagNarrowsTheRows(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{resp: sampleResponse()})

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list", "--kind", "Build")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(stdout.String(), "web-1") || !strings.Contains(stdout.String(), "build-1") {
		t.Errorf("output should list only Build rows:\n%s", stdout.String())
	}
}

func TestList_RejectsAnUnknownKindInsteadOfPrintingAnEmptyTable(t *testing.T) {
	// Arrange: a typo must not read as "no orphans of that kind". The kinds the
	// server reports are the source of truth, so the CLI keeps no list of its own.
	f, stdout := newTestFactory(t, &fakeAdmin{resp: sampleResponse()})

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list", "--kind", "Buidl")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "Buidl") {
		t.Fatalf("err = %v, want it to name the unknown kind", err)
	}
}

func TestList_ReportsTotalsAndTruncation(t *testing.T) {
	// Arrange
	resp := sampleResponse()
	resp.Truncated = true
	f, stdout := newTestFactory(t, &fakeAdmin{resp: resp})

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"Application=1", "Build=1", "Job=0", "truncated"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestList_JSONOutputStaysParseable(t *testing.T) {
	// Arrange: totals and the truncation notice go to stderr, never into the JSON.
	f, stdout := newTestFactory(t, &fakeAdmin{resp: sampleResponse()})
	var stderr strings.Builder
	f.IOStreams.ErrOut = &stderr

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list", "-o", "json")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(stdout.String(), "Application=1") {
		t.Errorf("stdout must hold only the JSON rows:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Application=1") {
		t.Errorf("stderr should carry the totals:\n%s", stderr.String())
	}
}

func TestList_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{err: status.Error(codes.PermissionDenied, "not an operator")})

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list")

	// Assert: an outage or denial is an error, never an empty table.
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestList_JSONPrintsAnEmptyArrayNotNullWhenThereAreNoOrphans(t *testing.T) {
	// Arrange
	resp := &applicationv1.ListOrphanedResourcesResponse{Counts: []*applicationv1.OrphanKindCount{{Kind: "Build"}}}
	f, stdout := newTestFactory(t, &fakeAdmin{resp: resp})
	f.IOStreams.ErrOut = &strings.Builder{}

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list", "-o", "json")

	// Assert: scripts iterate the output, so "no orphans" must be [] rather than null.
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Errorf("stdout = %q, want []", got)
	}
}

func TestList_WarnsWhichClustersCouldNotBeChecked(t *testing.T) {
	// Arrange
	resp := sampleResponse()
	resp.UnreachableClusterIds = []string{"wl2"}
	f, stdout := newTestFactory(t, &fakeAdmin{resp: resp})

	// Act
	err := execCommand(t, f, stdout, "orphaned-resources", "list")

	// Assert: the partial result must say it is partial and which cluster is missing.
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"wl2", "not checked"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}
