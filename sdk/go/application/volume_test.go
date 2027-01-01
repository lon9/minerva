package application_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

type mockVolumeServer struct {
	applicationv1.UnimplementedVolumeServiceServer
	listVolumes  func(*applicationv1.ListVolumesRequest) *applicationv1.ListVolumesResponse
	deleteVolume func(*applicationv1.DeleteVolumeRequest)
}

func (m *mockVolumeServer) ListVolumes(_ context.Context, r *applicationv1.ListVolumesRequest) (*applicationv1.ListVolumesResponse, error) {
	return m.listVolumes(r), nil
}

func (m *mockVolumeServer) DeleteVolume(_ context.Context, r *applicationv1.DeleteVolumeRequest) (*applicationv1.DeleteVolumeResponse, error) {
	m.deleteVolume(r)
	return &applicationv1.DeleteVolumeResponse{}, nil
}

func newVolumeTestClient(t *testing.T, srv applicationv1.VolumeServiceServer) *application.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	applicationv1.RegisterVolumeServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return application.NewClient(conn)
}

func TestListVolumes_FollowsPageTokens(t *testing.T) {
	// Arrange
	client := newVolumeTestClient(t, &mockVolumeServer{listVolumes: func(r *applicationv1.ListVolumesRequest) *applicationv1.ListVolumesResponse {
		if r.GetPageToken() == "" {
			return &applicationv1.ListVolumesResponse{Volumes: []*applicationv1.Volume{{VolumeId: "vol-1"}}, NextPageToken: "t2"}
		}
		return &applicationv1.ListVolumesResponse{Volumes: []*applicationv1.Volume{{VolumeId: "vol-2"}}}
	}})

	// Act
	var got []string
	for v, err := range client.ListVolumes(context.Background(), "p", "e") {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, v.GetVolumeId())
	}

	// Assert
	if len(got) != 2 || got[0] != "vol-1" || got[1] != "vol-2" {
		t.Fatalf("got %v", got)
	}
}

func TestDeleteVolume_SendsTheIDs(t *testing.T) {
	// Arrange
	var got *applicationv1.DeleteVolumeRequest
	client := newVolumeTestClient(t, &mockVolumeServer{deleteVolume: func(r *applicationv1.DeleteVolumeRequest) { got = r }})

	// Act
	err := client.DeleteVolume(context.Background(), "p", "e", "vol-1")

	// Assert
	if err != nil || got.GetProjectId() != "p" || got.GetEnvironmentId() != "e" || got.GetVolumeId() != "vol-1" {
		t.Fatalf("err=%v got=%v", err, got)
	}
}
