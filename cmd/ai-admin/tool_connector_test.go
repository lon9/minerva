package main

import (
	"context"
	"encoding/json"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type authRecordingProjects struct {
	projectv1.UnimplementedProjectServiceServer
	auth chan []string
}

func (s authRecordingProjects) GetProject(ctx context.Context, _ *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.auth <- md.Get("authorization")
	return &projectv1.Project{}, nil
}

// The in-process tools must reach the gateway with the caller's own token, so
// that they can read no more than the caller could.
func TestToolConnector_callsTheGatewayAsTheCaller(t *testing.T) {
	backend := authRecordingProjects{auth: make(chan []string, 1)}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer()
	projectv1.RegisterProjectServiceServer(srv, backend)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	session, err := toolConnector{host: lis.Addr().String()}.Connect(t.Context(), "user-token", []string{"project_get_project"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.(interface{ Close() error }).Close() })

	_, err = session.Run(t.Context(), "project_get_project", json.RawMessage(`{"project_id":"p"}`))

	require.NoError(t, err)
	require.Equal(t, []string{"Bearer user-token"}, <-backend.auth)
}
