package functions_test

import (
	"context"
	"strings"
	"testing"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

type fakeAdmin struct {
	functionv1.UnimplementedFunctionPlatformAdminServiceServer

	seen []*functionv1.ListFunctionsAcrossProjectsRequest
}

func (f *fakeAdmin) ListFunctionsAcrossProjects(_ context.Context, r *functionv1.ListFunctionsAcrossProjectsRequest) (*functionv1.ListFunctionsAcrossProjectsResponse, error) {
	f.seen = append(f.seen, r)
	return &functionv1.ListFunctionsAcrossProjectsResponse{Functions: []*functionv1.FunctionSummary{
		{FunctionId: "fn-1", ProjectId: "proj-a", EnvironmentId: "env-a", ClusterId: "west", Name: "hello", Hostname: "hello.example.test", InvocationAuth: "PUBLIC", ActiveVersionRef: "v3"},
	}}, nil
}

func TestList_PrintsEachFunctionWithItsProjectAndHostname(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "functions", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{"FUNCTION_ID", "PROJECT_ID", "HOSTNAME", "fn-1", "proj-a", "hello.example.test", "PUBLIC", "v3"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestList_ProjectFlagNarrowsTheServerQuery(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "functions", "list", "--project", "proj-a")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(admin.seen) == 0 || admin.seen[0].GetProjectId() != "proj-a" {
		t.Errorf("server requests = %v, want project_id proj-a", admin.seen)
	}
}
