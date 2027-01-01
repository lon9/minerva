package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// stubServiceOperatorClient is a minimal serviceoperatorv1.ServiceOperatorServiceClient
// fake for proving serviceOperatorDialCache reuses (rather than re-dials) a
// client per endpoint - its methods are never invoked by these tests.
type stubServiceOperatorClient struct {
	id int
}

func (stubServiceOperatorClient) DescribeCatalog(context.Context, *serviceoperatorv1.DescribeCatalogRequest, ...grpc.CallOption) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	return nil, nil
}

func (stubServiceOperatorClient) OnProjectServiceEnabled(context.Context, *serviceoperatorv1.OnProjectServiceEnabledRequest, ...grpc.CallOption) (*serviceoperatorv1.OnProjectServiceEnabledResponse, error) {
	return nil, nil
}

func (stubServiceOperatorClient) OnProjectDeleted(context.Context, *serviceoperatorv1.OnProjectDeletedRequest, ...grpc.CallOption) (*serviceoperatorv1.OnProjectDeletedResponse, error) {
	return nil, nil
}

func (stubServiceOperatorClient) OnEnvironmentDeleted(context.Context, *serviceoperatorv1.OnEnvironmentDeletedRequest, ...grpc.CallOption) (*serviceoperatorv1.OnEnvironmentDeletedResponse, error) {
	return nil, nil
}

func (stubServiceOperatorClient) OnTaskClosed(context.Context, *serviceoperatorv1.OnTaskClosedRequest, ...grpc.CallOption) (*serviceoperatorv1.OnTaskClosedResponse, error) {
	return nil, nil
}

func TestServiceOperatorDialCache_DialCached_ReusesTheClientForTheSameEndpoint(t *testing.T) {
	// Arrange
	var dialCount int32
	cache := newServiceOperatorDialCache(func(string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		n := atomic.AddInt32(&dialCount, 1)
		return stubServiceOperatorClient{id: int(n)}, nil
	})

	// Act
	first, err := cache.dialCached("https://notification-worker.internal")
	if err != nil {
		t.Fatalf("dialCached: %v", err)
	}
	second, err := cache.dialCached("https://notification-worker.internal")
	if err != nil {
		t.Fatalf("dialCached: %v", err)
	}

	// Assert
	if dialCount != 1 {
		t.Fatalf("dial called %d times for the same endpoint, want 1", dialCount)
	}
	if first != second {
		t.Fatalf("dialCached returned different clients for the same endpoint: %v != %v", first, second)
	}
}

func TestServiceOperatorDialCache_DialCached_DialsSeparatelyPerDistinctEndpoint(t *testing.T) {
	// Arrange
	var dialCount int32
	cache := newServiceOperatorDialCache(func(string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		n := atomic.AddInt32(&dialCount, 1)
		return stubServiceOperatorClient{id: int(n)}, nil
	})

	// Act
	if _, err := cache.dialCached("https://notification-worker.internal"); err != nil {
		t.Fatalf("dialCached: %v", err)
	}
	if _, err := cache.dialCached("https://audit-writer.internal"); err != nil {
		t.Fatalf("dialCached: %v", err)
	}

	// Assert
	if dialCount != 2 {
		t.Fatalf("dial called %d times for two distinct endpoints, want 2", dialCount)
	}
}

func TestServiceOperatorDialCache_DialCached_DoesNotCacheAFailedDial(t *testing.T) {
	// Arrange
	var dialCount int32
	wantErr := errors.New("dial failed")
	cache := newServiceOperatorDialCache(func(string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		n := atomic.AddInt32(&dialCount, 1)
		if n == 1 {
			return nil, wantErr
		}
		return stubServiceOperatorClient{id: int(n)}, nil
	})

	// Act
	if _, err := cache.dialCached("https://notification-worker.internal"); !errors.Is(err, wantErr) {
		t.Fatalf("dialCached error = %v, want %v", err, wantErr)
	}
	client, err := cache.dialCached("https://notification-worker.internal")
	if err != nil {
		t.Fatalf("dialCached (retry): %v", err)
	}

	// Assert
	if dialCount != 2 {
		t.Fatalf("dial called %d times, want 2 (a failed dial must not be cached)", dialCount)
	}
	if client == nil {
		t.Fatal("expected a client on the successful retry")
	}
}

// TestServiceOperatorDialCache_DialCached_SerializesConcurrentFirstDialsOfSameEndpoint
// proves the property dialCached's doc comment claims: holding the lock
// across the dial itself means concurrent first-callers for a not-yet-cached
// endpoint serialize into exactly one dial, and every caller observes the
// same cached client - not each racing its own independent dial.
func TestServiceOperatorDialCache_DialCached_SerializesConcurrentFirstDialsOfSameEndpoint(t *testing.T) {
	// Arrange
	var dialCount int32
	cache := newServiceOperatorDialCache(func(string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		n := atomic.AddInt32(&dialCount, 1)
		return stubServiceOperatorClient{id: int(n)}, nil
	})
	const goroutines = 20
	results := make([]serviceoperatorv1.ServiceOperatorServiceClient, goroutines)
	var wg sync.WaitGroup

	// Act
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			client, err := cache.dialCached("https://notification-worker.internal")
			if err != nil {
				t.Errorf("dialCached: %v", err)
				return
			}
			results[i] = client
		}(i)
	}
	wg.Wait()

	// Assert
	if dialCount != 1 {
		t.Fatalf("dial called %d times concurrently for one endpoint, want 1", dialCount)
	}
	for i, client := range results {
		if client != results[0] {
			t.Fatalf("goroutine %d got a different client than goroutine 0", i)
		}
	}
}
