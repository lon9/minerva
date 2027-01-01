package mcpadapter

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
)

// stubConn is a minimal grpc.ClientConnInterface: RegisterAll only needs to
// reach protomcp.RegisterAll with it, not actually invoke any RPC in these
// tests.
type stubConn struct{}

func (stubConn) Invoke(context.Context, string, any, any, ...grpc.CallOption) error {
	return errors.New("stubConn: not used by these tests")
}

func (stubConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, errors.New("stubConn: not used by these tests")
}

func TestRegisterAll_delegatesToProtomcpAndRegistersTools(t *testing.T) {
	// Arrange & Act: confirms this package's RegisterAll actually wires through
	// to protomcp.RegisterAll rather than silently doing nothing.
	tools := listRegisteredTools(t)

	// Assert
	if _, ok := tools["project_list_projects"]; !ok {
		t.Fatalf("ListTools = %v, want it to include project_list_projects", tools)
	}
}
