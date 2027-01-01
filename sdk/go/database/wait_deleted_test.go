package database_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type goneDatabaseServer struct {
	databasev1.UnimplementedDatabaseServiceServer
}

func (goneDatabaseServer) GetDatabase(context.Context, *databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestWaitDatabaseDeleted_ReturnsOnceItIsNotFound(t *testing.T) {
	// Arrange
	client := newTestClient(t, goneDatabaseServer{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	err := client.WaitDatabaseDeleted(ctx, "p", "e", "d", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitDatabaseDeleted: %v", err)
	}
}
