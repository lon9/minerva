package functionplatform_test

import (
	"context"
	"testing"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

type mockServer struct {
	functionv1.UnimplementedFunctionPlatformAdminServiceServer
	list func(*functionv1.ListFunctionsAcrossProjectsRequest) (*functionv1.ListFunctionsAcrossProjectsResponse, error)
}

func (m *mockServer) ListFunctionsAcrossProjects(_ context.Context, r *functionv1.ListFunctionsAcrossProjectsRequest) (*functionv1.ListFunctionsAcrossProjectsResponse, error) {
	return m.list(r)
}

func TestListFunctionsAcrossProjects_PassesProjectFilterAndFollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*functionv1.ListFunctionsAcrossProjectsRequest
	client := newTestClient(t, &mockServer{
		list: func(r *functionv1.ListFunctionsAcrossProjectsRequest) (*functionv1.ListFunctionsAcrossProjectsResponse, error) {
			seen = append(seen, r)
			if r.GetPageToken() == "" {
				return &functionv1.ListFunctionsAcrossProjectsResponse{Functions: []*functionv1.FunctionSummary{{FunctionId: "fn1"}}, NextPageToken: "p2"}, nil
			}
			return &functionv1.ListFunctionsAcrossProjectsResponse{Functions: []*functionv1.FunctionSummary{{FunctionId: "fn2"}}}, nil
		},
	})

	// Act
	var ids []string
	for fn, err := range client.ListFunctionsAcrossProjects(context.Background(), "proj-1") {
		if err != nil {
			t.Fatalf("ListFunctionsAcrossProjects: %v", err)
		}
		ids = append(ids, fn.GetFunctionId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "fn1" || ids[1] != "fn2" {
		t.Fatalf("ids = %v, want [fn1 fn2]", ids)
	}
	if seen[0].GetProjectId() != "proj-1" || seen[1].GetPageToken() != "p2" {
		t.Errorf("requests = %v, want the project filter on every page and the token on page 2", seen)
	}
}
