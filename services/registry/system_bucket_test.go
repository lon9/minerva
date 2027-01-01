package registry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

type fakeBucketClient struct {
	mu       sync.Mutex
	requests []*storagev1.EnsureSystemBucketRequest
	// results are consumed one per call; the last one repeats.
	results []error
	name    string
}

func (f *fakeBucketClient) EnsureSystemBucket(_ context.Context, in *storagev1.EnsureSystemBucketRequest, _ ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, in)
	idx := len(f.requests) - 1
	if idx >= len(f.results) {
		idx = len(f.results) - 1
	}
	if err := f.results[idx]; err != nil {
		return nil, err
	}
	return &storagev1.EnsureSystemBucketResponse{BucketName: f.name}, nil
}

func (f *fakeBucketClient) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestBucketEnsurer_Ensure_RequestsBlobsBucketWithoutVersioning(t *testing.T) {
	// Arrange
	client := &fakeBucketClient{results: []error{nil}, name: "sys-registry-blobs"}
	ensurer := NewBucketEnsurer(client, quietLogger())

	// Act
	name, err := ensurer.Ensure(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if name != "sys-registry-blobs" {
		t.Errorf("bucket name = %q, want sys-registry-blobs", name)
	}
	req := client.requests[0]
	if req.GetPurpose() != "blobs" {
		t.Errorf("purpose = %q, want blobs", req.GetPurpose())
	}
	if req.GetVersioningEnabled() {
		t.Error("versioning must stay off: zot GC deletes blobs and versioned buckets would retain them")
	}
}

func TestBucketEnsurer_Ensure_WrapsStorageError(t *testing.T) {
	// Arrange
	boom := errors.New("storage down")
	ensurer := NewBucketEnsurer(&fakeBucketClient{results: []error{boom}}, quietLogger())

	// Act
	_, err := ensurer.Ensure(context.Background())

	// Assert
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
}

func TestBucketEnsurer_Run_RetriesUntilStorageRecovers(t *testing.T) {
	// Arrange
	client := &fakeBucketClient{results: []error{errors.New("down"), errors.New("down"), nil}, name: "sys-registry-blobs"}
	ensurer := NewBucketEnsurer(client, quietLogger(), WithBucketRetryInterval(time.Millisecond))

	// Act
	done := make(chan struct{})
	go func() { ensurer.Run(context.Background()); close(done) }()

	// Assert
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after storage recovered")
	}
	if got := client.calls(); got != 3 {
		t.Errorf("EnsureSystemBucket calls = %d, want 3 (2 failures then success)", got)
	}
}

func TestBucketEnsurer_Run_StopsWhenContextCancelled(t *testing.T) {
	// Arrange
	client := &fakeBucketClient{results: []error{errors.New("down")}}
	ensurer := NewBucketEnsurer(client, quietLogger(), WithBucketRetryInterval(time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())

	// Act
	done := make(chan struct{})
	go func() { ensurer.Run(ctx); close(done) }()
	cancel()

	// Assert
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after the context was cancelled")
	}
}
