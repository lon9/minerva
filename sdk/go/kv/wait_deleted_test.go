package kv_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

type goneKVStoreServer struct {
	kvv1.UnimplementedKVServiceServer
}

func (goneKVStoreServer) GetKVStore(context.Context, *kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestWaitKVStoreDeleted_ReturnsOnceItIsNotFound(t *testing.T) {
	// Arrange
	client := newTestClient(t, goneKVStoreServer{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	err := client.WaitKVStoreDeleted(ctx, "p", "e", "k", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitKVStoreDeleted: %v", err)
	}
}
