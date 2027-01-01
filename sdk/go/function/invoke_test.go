package function_test

import (
	"context"
	"testing"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

type invokeServer struct {
	functionv1.UnimplementedFunctionServiceServer
	got *functionv1.InvokeFunctionRequest
}

func (s *invokeServer) InvokeFunction(_ context.Context, r *functionv1.InvokeFunctionRequest) (*functionv1.InvokeFunctionResponse, error) {
	s.got = r
	return &functionv1.InvokeFunctionResponse{}, nil
}

func TestInvokeFunction_ForwardsTheRequest(t *testing.T) {
	// Arrange
	srv := &invokeServer{}
	c := newTestClient(t, srv)

	// Act
	_, err := c.InvokeFunction(context.Background(), &functionv1.InvokeFunctionRequest{
		ProjectId: "p1", EnvironmentId: "e1", FunctionId: "f1", Method: "GET", Path: "/hello",
	})

	// Assert
	if err != nil {
		t.Fatalf("InvokeFunction: %v", err)
	}
	if srv.got.GetFunctionId() != "f1" || srv.got.GetPath() != "/hello" {
		t.Fatalf("server saw %v", srv.got)
	}
}
