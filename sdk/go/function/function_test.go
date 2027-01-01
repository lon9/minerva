package function_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/function"
)

type mockServer struct {
	functionv1.UnimplementedFunctionServiceServer
	create   func(*functionv1.CreateFunctionRequest) (*functionv1.Function, error)
	get      func(*functionv1.GetFunctionRequest) (*functionv1.Function, error)
	list     func(*functionv1.ListFunctionsRequest) (*functionv1.ListFunctionsResponse, error)
	update   func(*functionv1.UpdateFunctionRequest) (*functionv1.Function, error)
	del      func(*functionv1.DeleteFunctionRequest) (*functionv1.DeleteFunctionResponse, error)
	createV  func(*functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error)
	getV     func(*functionv1.GetFunctionVersionRequest) (*functionv1.FunctionVersion, error)
	listV    func(*functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error)
	activate func(*functionv1.ActivateFunctionVersionRequest) (*functionv1.Function, error)
	deploy   func(*functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error)
}

func (m *mockServer) CreateFunction(_ context.Context, r *functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
	return m.create(r)
}
func (m *mockServer) GetFunction(_ context.Context, r *functionv1.GetFunctionRequest) (*functionv1.Function, error) {
	return m.get(r)
}
func (m *mockServer) ListFunctions(_ context.Context, r *functionv1.ListFunctionsRequest) (*functionv1.ListFunctionsResponse, error) {
	return m.list(r)
}
func (m *mockServer) UpdateFunction(_ context.Context, r *functionv1.UpdateFunctionRequest) (*functionv1.Function, error) {
	return m.update(r)
}
func (m *mockServer) DeleteFunction(_ context.Context, r *functionv1.DeleteFunctionRequest) (*functionv1.DeleteFunctionResponse, error) {
	return m.del(r)
}
func (m *mockServer) CreateFunctionVersion(_ context.Context, r *functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	return m.createV(r)
}
func (m *mockServer) GetFunctionVersion(_ context.Context, r *functionv1.GetFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
	return m.getV(r)
}
func (m *mockServer) ListFunctionVersions(_ context.Context, r *functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
	return m.listV(r)
}
func (m *mockServer) ActivateFunctionVersion(_ context.Context, r *functionv1.ActivateFunctionVersionRequest) (*functionv1.Function, error) {
	return m.activate(r)
}
func (m *mockServer) DeployFunction(_ context.Context, r *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error) {
	return m.deploy(r)
}

func TestCreateFunction_SendsRequestAndReturnsTheFunction(t *testing.T) {
	// Arrange
	var got *functionv1.CreateFunctionRequest
	client := newTestClient(t, &mockServer{create: func(r *functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
		got = r
		return &functionv1.Function{FunctionId: "f1", Name: r.Name}, nil
	}})

	// Act
	fn, err := client.CreateFunction(context.Background(), &functionv1.CreateFunctionRequest{ProjectId: "p", EnvironmentId: "e", Name: "hello"})

	// Assert
	if err != nil {
		t.Fatalf("CreateFunction: %v", err)
	}
	if fn.FunctionId != "f1" || got.ProjectId != "p" || got.EnvironmentId != "e" {
		t.Errorf("fn=%v req=%v", fn, got)
	}
}

func TestCreateFunction_RetriesWhileTheNamespaceIsNotReady(t *testing.T) {
	// Arrange
	calls := 0
	srv := &mockServer{create: func(*functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
		calls++
		if calls < 3 {
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		}
		return &functionv1.Function{FunctionId: "f1"}, nil
	}}
	client := newTestClient(t, srv, function.WithCreateRetry(5, time.Millisecond))

	// Act
	_, err := client.CreateFunction(context.Background(), &functionv1.CreateFunctionRequest{})

	// Assert
	if err != nil || calls != 3 {
		t.Errorf("err=%v calls=%d, want nil and 3", err, calls)
	}
}

func TestCreateFunction_DoesNotRetryOtherErrors(t *testing.T) {
	// Arrange
	calls := 0
	client := newTestClient(t, &mockServer{create: func(*functionv1.CreateFunctionRequest) (*functionv1.Function, error) {
		calls++
		return nil, status.Error(codes.AlreadyExists, "name taken")
	}}, function.WithCreateRetry(5, time.Millisecond))

	// Act
	_, err := client.CreateFunction(context.Background(), &functionv1.CreateFunctionRequest{})

	// Assert
	if status.Code(err) != codes.AlreadyExists || calls != 1 {
		t.Errorf("err=%v calls=%d, want AlreadyExists and 1", err, calls)
	}
}

func TestGetFunction_SendsTheScope(t *testing.T) {
	// Arrange
	var got *functionv1.GetFunctionRequest
	client := newTestClient(t, &mockServer{get: func(r *functionv1.GetFunctionRequest) (*functionv1.Function, error) {
		got = r
		return &functionv1.Function{FunctionId: r.FunctionId}, nil
	}})

	// Act
	fn, err := client.GetFunction(context.Background(), "p", "e", "f1")

	// Assert
	if err != nil || fn.FunctionId != "f1" || got.ProjectId != "p" || got.EnvironmentId != "e" {
		t.Errorf("fn=%v req=%v err=%v", fn, got, err)
	}
}

func TestListFunctions_FollowsPageTokens(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{list: func(r *functionv1.ListFunctionsRequest) (*functionv1.ListFunctionsResponse, error) {
		if r.PageToken == "" {
			return &functionv1.ListFunctionsResponse{Functions: []*functionv1.Function{{FunctionId: "a"}}, NextPageToken: "n"}, nil
		}
		return &functionv1.ListFunctionsResponse{Functions: []*functionv1.Function{{FunctionId: "b"}}}, nil
	}})

	// Act
	var ids []string
	for fn, err := range client.ListFunctions(context.Background(), "p", "e") {
		if err != nil {
			t.Fatalf("ListFunctions: %v", err)
		}
		ids = append(ids, fn.FunctionId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Errorf("ids=%v, want [a b]", ids)
	}
}

func TestUpdateFunction_SendsTheResourceAndMask(t *testing.T) {
	// Arrange
	var got *functionv1.UpdateFunctionRequest
	client := newTestClient(t, &mockServer{update: func(r *functionv1.UpdateFunctionRequest) (*functionv1.Function, error) {
		got = r
		return &functionv1.Function{FunctionId: r.FunctionId, Settings: r.GetResource().GetSettings()}, nil
	}})

	// Act
	_, err := client.UpdateFunction(context.Background(), &functionv1.UpdateFunctionRequest{
		FunctionId: "f1", Resource: &functionv1.Function{Settings: &functionv1.FunctionSettings{DisplayName: "Hello"}},
	})

	// Assert
	if err != nil || got.GetResource().GetSettings().GetDisplayName() != "Hello" {
		t.Errorf("req=%v err=%v", got, err)
	}
}

func TestDeleteFunction_SendsTheIDs(t *testing.T) {
	// Arrange
	var got *functionv1.DeleteFunctionRequest
	client := newTestClient(t, &mockServer{del: func(r *functionv1.DeleteFunctionRequest) (*functionv1.DeleteFunctionResponse, error) {
		got = r
		return &functionv1.DeleteFunctionResponse{}, nil
	}})

	// Act
	err := client.DeleteFunction(context.Background(), "p", "e", "f1")

	// Assert
	if err != nil || got.FunctionId != "f1" || got.ProjectId != "p" {
		t.Errorf("req=%v err=%v", got, err)
	}
}

func TestCreateFunctionVersion_SendsRequest(t *testing.T) {
	// Arrange
	var got *functionv1.CreateFunctionVersionRequest
	client := newTestClient(t, &mockServer{createV: func(r *functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
		got = r
		return &functionv1.FunctionVersion{FunctionVersionId: "v1", BuildId: r.BuildId}, nil
	}})

	// Act
	v, err := client.CreateFunctionVersion(context.Background(), &functionv1.CreateFunctionVersionRequest{FunctionId: "f1", BuildId: "b1"})

	// Assert
	if err != nil || v.FunctionVersionId != "v1" || got.BuildId != "b1" {
		t.Errorf("v=%v req=%v err=%v", v, got, err)
	}
}

func TestGetFunctionVersion_SendsTheScope(t *testing.T) {
	// Arrange
	var got *functionv1.GetFunctionVersionRequest
	client := newTestClient(t, &mockServer{getV: func(r *functionv1.GetFunctionVersionRequest) (*functionv1.FunctionVersion, error) {
		got = r
		return &functionv1.FunctionVersion{FunctionVersionId: r.FunctionVersionId}, nil
	}})

	// Act
	v, err := client.GetFunctionVersion(context.Background(), "p", "e", "v1")

	// Assert
	if err != nil || v.FunctionVersionId != "v1" || got.EnvironmentId != "e" {
		t.Errorf("v=%v req=%v err=%v", v, got, err)
	}
}

func TestListFunctionVersions_FollowsPageTokens(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{listV: func(r *functionv1.ListFunctionVersionsRequest) (*functionv1.ListFunctionVersionsResponse, error) {
		if r.FunctionId != "f1" {
			t.Errorf("function_id=%q", r.FunctionId)
		}
		if r.PageToken == "" {
			return &functionv1.ListFunctionVersionsResponse{Versions: []*functionv1.FunctionVersion{{FunctionVersionId: "a"}}, NextPageToken: "n"}, nil
		}
		return &functionv1.ListFunctionVersionsResponse{Versions: []*functionv1.FunctionVersion{{FunctionVersionId: "b"}}}, nil
	}})

	// Act
	var ids []string
	for v, err := range client.ListFunctionVersions(context.Background(), "p", "e", "f1") {
		if err != nil {
			t.Fatalf("ListFunctionVersions: %v", err)
		}
		ids = append(ids, v.FunctionVersionId)
	}

	// Assert
	if len(ids) != 2 || ids[1] != "b" {
		t.Errorf("ids=%v", ids)
	}
}

func TestActivateFunctionVersion_SendsTheIDs(t *testing.T) {
	// Arrange
	var got *functionv1.ActivateFunctionVersionRequest
	client := newTestClient(t, &mockServer{activate: func(r *functionv1.ActivateFunctionVersionRequest) (*functionv1.Function, error) {
		got = r
		return &functionv1.Function{FunctionId: r.FunctionId, ActiveVersionRef: r.FunctionVersionId}, nil
	}})

	// Act
	fn, err := client.ActivateFunctionVersion(context.Background(), "p", "e", "f1", "v2")

	// Assert
	if err != nil || fn.ActiveVersionRef != "v2" || got.FunctionVersionId != "v2" {
		t.Errorf("fn=%v req=%v err=%v", fn, got, err)
	}
}

func TestDeployFunction_SendsRequestAndReturnsTheResponse(t *testing.T) {
	// Arrange
	var got *functionv1.DeployFunctionRequest
	client := newTestClient(t, &mockServer{deploy: func(r *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error) {
		got = r
		return &functionv1.DeployFunctionResponse{BuildId: "b1"}, nil
	}})

	// Act
	resp, err := client.DeployFunction(context.Background(), &functionv1.DeployFunctionRequest{FunctionId: "f1", Runtime: "go"})

	// Assert
	if err != nil || resp.BuildId != "b1" || got.Runtime != "go" {
		t.Errorf("resp=%v req=%v err=%v", resp, got, err)
	}
}
