package kv_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/sdk/go/kv"
	sdkstatus "github.com/lon9/minerva/sdk/go/status"
)

// mockServer records the last request of each RPC and answers with the canned reply.
type mockServer struct {
	kvv1.UnimplementedKVServiceServer

	create func(*kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error)
	get    func(*kvv1.GetKVStoreRequest) (*kvv1.KVStore, error)
	list   func(*kvv1.ListKVStoresRequest) (*kvv1.ListKVStoresResponse, error)

	got any
}

func (m *mockServer) CreateKVStore(_ context.Context, r *kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error) {
	m.got = r
	return m.create(r)
}
func (m *mockServer) GetKVStore(_ context.Context, r *kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
	m.got = r
	if m.get != nil {
		return m.get(r)
	}
	return &kvv1.KVStore{KvStoreId: r.KvStoreId}, nil
}
func (m *mockServer) ListKVStores(_ context.Context, r *kvv1.ListKVStoresRequest) (*kvv1.ListKVStoresResponse, error) {
	return m.list(r)
}
func (m *mockServer) UpdateKVStore(_ context.Context, r *kvv1.UpdateKVStoreRequest) (*kvv1.KVStore, error) {
	m.got = r
	return r.Resource, nil
}
func (m *mockServer) DeleteKVStore(_ context.Context, r *kvv1.DeleteKVStoreRequest) (*kvv1.DeleteKVStoreResponse, error) {
	m.got = r
	return &kvv1.DeleteKVStoreResponse{ReferencingConfigRevisions: []string{"rev-1"}}, nil
}
func (m *mockServer) StopKVStore(_ context.Context, r *kvv1.StopKVStoreRequest) (*kvv1.KVStore, error) {
	m.got = r
	return &kvv1.KVStore{KvStoreId: r.KvStoreId, Suspended: true}, nil
}
func (m *mockServer) StartKVStore(_ context.Context, r *kvv1.StartKVStoreRequest) (*kvv1.KVStore, error) {
	m.got = r
	return &kvv1.KVStore{KvStoreId: r.KvStoreId}, nil
}
func (m *mockServer) GetConnectionInfo(_ context.Context, r *kvv1.GetConnectionInfoRequest) (*kvv1.ConnectionInfo, error) {
	m.got = r
	return &kvv1.ConnectionInfo{Host: "h", Port: 6379}, nil
}
func (m *mockServer) ReadKVCredentials(_ context.Context, r *kvv1.ReadKVCredentialsRequest) (*kvv1.KVCredentials, error) {
	m.got = r
	return &kvv1.KVCredentials{User: "app", Password: "pw"}, nil
}
func (m *mockServer) RotateKVCredentials(_ context.Context, r *kvv1.RotateKVCredentialsRequest) (*kvv1.RotateKVCredentialsResponse, error) {
	m.got = r
	return &kvv1.RotateKVCredentialsResponse{ReferencingConfigRevisions: []string{"rev-2"}}, nil
}

func TestCreateKVStore_RetriesWhileTheNamespaceIsNotReady(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	srv := &mockServer{create: func(r *kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error) {
		if calls.Add(1) < 3 {
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		}
		return &kvv1.KVStore{KvStoreId: "kv-1", Name: r.Name}, nil
	}}
	client := newTestClient(t, srv, kv.WithCreateRetry(5, time.Millisecond))

	// Act
	got, err := client.CreateKVStore(context.Background(), &kvv1.CreateKVStoreRequest{ProjectId: "p", EnvironmentId: "e", Name: "cache"})

	// Assert
	if err != nil {
		t.Fatalf("CreateKVStore: %v", err)
	}
	if got.KvStoreId != "kv-1" || calls.Load() != 3 {
		t.Errorf("kv_store_id=%q calls=%d, want kv-1 after 3 attempts", got.KvStoreId, calls.Load())
	}
}

func TestCreateKVStore_StopsRetryingOtherErrors(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	srv := &mockServer{create: func(*kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error) {
		calls.Add(1)
		return nil, status.Error(codes.PermissionDenied, "no")
	}}
	client := newTestClient(t, srv, kv.WithCreateRetry(5, time.Millisecond))

	// Act
	_, err := client.CreateKVStore(context.Background(), &kvv1.CreateKVStoreRequest{})

	// Assert
	if status.Code(err) != codes.PermissionDenied || calls.Load() != 1 {
		t.Errorf("err=%v calls=%d, want PermissionDenied after 1 attempt", err, calls.Load())
	}
}

func TestListKVStores_FollowsPages(t *testing.T) {
	// Arrange
	srv := &mockServer{list: func(r *kvv1.ListKVStoresRequest) (*kvv1.ListKVStoresResponse, error) {
		if r.PageToken == "" {
			return &kvv1.ListKVStoresResponse{KvStores: []*kvv1.KVStore{{KvStoreId: "a"}}, NextPageToken: "t2"}, nil
		}
		return &kvv1.ListKVStoresResponse{KvStores: []*kvv1.KVStore{{KvStoreId: "b"}}}, nil
	}}
	client := newTestClient(t, srv)

	// Act
	var ids []string
	for k, err := range client.ListKVStores(context.Background(), "p", "e") {
		if err != nil {
			t.Fatalf("ListKVStores: %v", err)
		}
		ids = append(ids, k.KvStoreId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Errorf("ids = %v, want [a b]", ids)
	}
}

func TestRPCs_CarryTheIdentifiersAndReplies(t *testing.T) {
	ctx := context.Background()
	srv := &mockServer{}
	client := newTestClient(t, srv)

	if _, err := client.GetKVStore(ctx, "p", "e", "kv"); err != nil {
		t.Fatal(err)
	}
	if r := srv.got.(*kvv1.GetKVStoreRequest); r.ProjectId != "p" || r.EnvironmentId != "e" || r.KvStoreId != "kv" {
		t.Errorf("get request = %v", r)
	}

	upd := &kvv1.UpdateKVStoreRequest{ProjectId: "p", EnvironmentId: "e", KvStoreId: "kv",
		Resource:   &kvv1.KVStore{Plan: kvv1.KVPlan_KV_PLAN_SMALL},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"plan"}}}
	if got, err := client.UpdateKVStore(ctx, upd); err != nil || got.Plan != kvv1.KVPlan_KV_PLAN_SMALL {
		t.Errorf("UpdateKVStore = %v, %v", got, err)
	}

	del, err := client.DeleteKVStore(ctx, "p", "e", "kv")
	if err != nil || len(del.ReferencingConfigRevisions) != 1 {
		t.Errorf("DeleteKVStore = %v, %v", del, err)
	}
	if k, err := client.StopKVStore(ctx, "p", "e", "kv"); err != nil || !k.Suspended {
		t.Errorf("StopKVStore = %v, %v", k, err)
	}
	if k, err := client.StartKVStore(ctx, "p", "e", "kv"); err != nil || k.Suspended {
		t.Errorf("StartKVStore = %v, %v", k, err)
	}
	if ci, err := client.GetConnectionInfo(ctx, "p", "e", "kv"); err != nil || ci.Port != 6379 {
		t.Errorf("GetConnectionInfo = %v, %v", ci, err)
	}
	if cr, err := client.ReadKVCredentials(ctx, "p", "e", "kv"); err != nil || cr.Password != "pw" {
		t.Errorf("ReadKVCredentials = %v, %v", cr, err)
	}
	rot, err := client.RotateKVCredentials(ctx, "p", "e", "kv")
	if err != nil || rot.ReferencingConfigRevisions[0] != "rev-2" {
		t.Errorf("RotateKVCredentials = %v, %v", rot, err)
	}
}

func kvWithPhase(p commonv1.ResourcePhase) *kvv1.KVStore {
	return &kvv1.KVStore{KvStoreId: "kv-1", Status: &kvv1.KVStatus{Phase: p}}
}

func TestWaitKVStore_ReturnsOnceTheStoreIsAvailable(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	phases := []commonv1.ResourcePhase{
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	}
	client := newTestClient(t, &mockServer{get: func(*kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
		return kvWithPhase(phases[int(calls.Add(1))-1]), nil
	}})

	// Act
	k, err := client.WaitKVStore(context.Background(), "p", "e", "kv-1", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitKVStore: %v", err)
	}
	if !sdkstatus.Available(kv.ResourceStatus(k)) || calls.Load() != 2 {
		t.Errorf("phase=%v calls=%d, want AVAILABLE after 2 reads", k.GetStatus().GetPhase(), calls.Load())
	}
}

func TestWaitKVStore_ReturnsAFailedStoreWithoutAnError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{get: func(*kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
		return kvWithPhase(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED), nil
	}})

	// Act
	k, err := client.WaitKVStore(context.Background(), "p", "e", "kv-1", time.Millisecond)

	// Assert
	if err != nil || k.GetStatus().GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_FAILED {
		t.Errorf("k=%v err=%v, want FAILED and no error", k, err)
	}
}
