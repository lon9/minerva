package workloadidentity

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakePlacementClient struct {
	resp *projectv1.GetEnvironmentPlacementResponse
	err  error
	got  string
}

func (f *fakePlacementClient) GetEnvironmentPlacement(_ context.Context, in *projectv1.GetEnvironmentPlacementRequest, _ ...grpc.CallOption) (*projectv1.GetEnvironmentPlacementResponse, error) {
	f.got = in.GetEnvironmentId()
	return f.resp, f.err
}

func TestProjectEnvironmentLookup_ReturnsThePlacement(t *testing.T) {
	// Arrange
	c := &fakePlacementClient{resp: &projectv1.GetEnvironmentPlacementResponse{ProjectId: "p1", ClusterId: "wl2"}}

	// Act
	got, err := NewProjectEnvironmentLookup(c).LookupEnvironment(context.Background(), "env-1")

	// Assert
	if err != nil {
		t.Fatalf("LookupEnvironment: %v", err)
	}
	if got != (EnvironmentPlacement{ProjectID: "p1", ClusterID: "wl2"}) || c.got != "env-1" {
		t.Fatalf("got %+v for %q", got, c.got)
	}
}

func TestProjectEnvironmentLookup_MapsNotFoundAndKeepsOtherErrorsDistinct(t *testing.T) {
	// Arrange
	notFound := &fakePlacementClient{err: status.Error(codes.NotFound, "gone")}
	down := &fakePlacementClient{err: status.Error(codes.Unavailable, "down")}

	// Act
	_, errNotFound := NewProjectEnvironmentLookup(notFound).LookupEnvironment(context.Background(), "e")
	_, errDown := NewProjectEnvironmentLookup(down).LookupEnvironment(context.Background(), "e")

	// Assert
	if !errors.Is(errNotFound, ErrEnvironmentNotFound) {
		t.Fatalf("NotFound -> %v, want ErrEnvironmentNotFound", errNotFound)
	}
	if errDown == nil || errors.Is(errDown, ErrEnvironmentNotFound) {
		t.Fatalf("Unavailable -> %v, want a non-NotFound error", errDown)
	}
}
