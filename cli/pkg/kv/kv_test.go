package kv_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

type fakeKVServer struct {
	kvv1.UnimplementedKVServiceServer

	created *kvv1.CreateKVStoreRequest
	updated *kvv1.UpdateKVStoreRequest
	deleted *kvv1.DeleteKVStoreRequest
	stopped *kvv1.StopKVStoreRequest
	started *kvv1.StartKVStoreRequest
	rotated *kvv1.RotateKVCredentialsRequest
	read    *kvv1.ReadKVCredentialsRequest
}

func (f *fakeKVServer) CreateKVStore(_ context.Context, r *kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error) {
	f.created = r
	return &kvv1.KVStore{KvStoreId: "kv-1", Name: r.Name, Plan: r.Plan, EvictionPolicy: r.EvictionPolicy,
		Status: &kvv1.KVStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS}}, nil
}

func (f *fakeKVServer) GetKVStore(_ context.Context, r *kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
	return &kvv1.KVStore{KvStoreId: r.KvStoreId, Etag: "e1", Name: "cache", Plan: kvv1.KVPlan_KV_PLAN_SMALL,
		EvictionPolicy: kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_ALLKEYS_LRU,
		Status:         &kvv1.KVStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Endpoint: &kvv1.KVEndpoint{Host: "kv-1", Port: 6379}}}, nil
}

func (f *fakeKVServer) ListKVStores(context.Context, *kvv1.ListKVStoresRequest) (*kvv1.ListKVStoresResponse, error) {
	return &kvv1.ListKVStoresResponse{KvStores: []*kvv1.KVStore{{KvStoreId: kvID, Name: "cache"}}}, nil
}

func (f *fakeKVServer) UpdateKVStore(_ context.Context, r *kvv1.UpdateKVStoreRequest) (*kvv1.KVStore, error) {
	f.updated = r
	return r.Resource, nil
}

func (f *fakeKVServer) DeleteKVStore(_ context.Context, r *kvv1.DeleteKVStoreRequest) (*kvv1.DeleteKVStoreResponse, error) {
	f.deleted = r
	return &kvv1.DeleteKVStoreResponse{ReferencingConfigRevisions: []string{"cfg-7"}}, nil
}

func (f *fakeKVServer) StopKVStore(_ context.Context, r *kvv1.StopKVStoreRequest) (*kvv1.KVStore, error) {
	f.stopped = r
	return &kvv1.KVStore{KvStoreId: r.KvStoreId, Suspended: true}, nil
}

func (f *fakeKVServer) StartKVStore(_ context.Context, r *kvv1.StartKVStoreRequest) (*kvv1.KVStore, error) {
	f.started = r
	return &kvv1.KVStore{KvStoreId: r.KvStoreId}, nil
}

func (f *fakeKVServer) GetConnectionInfo(context.Context, *kvv1.GetConnectionInfoRequest) (*kvv1.ConnectionInfo, error) {
	return &kvv1.ConnectionInfo{Host: "kv-1", Port: 6379, User: "app", Uri: "rediss://app@kv-1:6379"}, nil
}

func (f *fakeKVServer) ReadKVCredentials(_ context.Context, r *kvv1.ReadKVCredentialsRequest) (*kvv1.KVCredentials, error) {
	f.read = r
	return &kvv1.KVCredentials{User: "app", Password: "s3cret", Uri: "rediss://app:s3cret@kv-1:6379"}, nil
}

func (f *fakeKVServer) RotateKVCredentials(_ context.Context, r *kvv1.RotateKVCredentialsRequest) (*kvv1.RotateKVCredentialsResponse, error) {
	f.rotated = r
	return &kvv1.RotateKVCredentialsResponse{ReferencingConfigRevisions: []string{"cfg-9"}}, nil
}

func scope(sub ...string) []string { return append(sub, "--project", "p1", "--environment", "e1") }

func TestCreate_MapsFlagsToTheRequest(t *testing.T) {
	// Arrange
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	// Act
	err := execKVCommand(t, f, out, scope("kv", "create", "--name", "cache", "--plan", "nano", "--eviction-policy", "volatile-lru")...)

	// Assert
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	r := srv.created
	if r.Name != "cache" || r.Plan != kvv1.KVPlan_KV_PLAN_NANO || r.EvictionPolicy != kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_VOLATILE_LRU {
		t.Errorf("request = %v", r)
	}
	if !strings.Contains(out.String(), "kv-1") {
		t.Errorf("output lacks the new id: %q", out)
	}
}

func TestCreate_RejectsAnUnknownPlanAndPolicyWithoutCallingTheServer(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"plan", scope("kv", "create", "--name", "c", "--plan", "huge"), "--plan"},
		{"policy", scope("kv", "create", "--name", "c", "--plan", "nano", "--eviction-policy", "lfu"), "--eviction-policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			srv := &fakeKVServer{}
			f, out := newTestFactory(t, srv)

			// Act
			err := execKVCommand(t, f, out, tc.args...)

			// Assert
			if err == nil || !strings.Contains(err.Error(), tc.want) || srv.created != nil {
				t.Errorf("err=%v created=%v, want an error naming %s and no RPC", err, srv.created, tc.want)
			}
		})
	}
}

func TestGet_ResolvesANameToItsID(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeKVServer{})

	// Act
	err := execKVCommand(t, f, out, scope("kv", "get", "cache")...)

	// Assert
	if err != nil || !strings.Contains(out.String(), "kv-1:6379") || !strings.Contains(out.String(), "allkeys-lru") {
		t.Errorf("err=%v out=%q, want the endpoint and policy", err, out)
	}
}

func TestList_PrintsTheStores(t *testing.T) {
	f, out := newTestFactory(t, &fakeKVServer{})

	if err := execKVCommand(t, f, out, scope("kv", "list")...); err != nil || !strings.Contains(out.String(), "cache") {
		t.Errorf("err=%v out=%q", err, out)
	}
}

func TestUpdate_SendsOnlyTheChangedFieldsInTheMask(t *testing.T) {
	// Arrange
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	// Act
	err := execKVCommand(t, f, out, scope("kv", "update", kvID, "--plan", "medium", "--yes")...)

	// Assert
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if srv.updated.Resource.Etag != "e1" {
		t.Errorf("etag = %q, want the one read", srv.updated.Resource.Etag)
	}
	if got := srv.updated.UpdateMask.Paths; len(got) != 1 || got[0] != "plan" {
		t.Errorf("mask = %v, want [plan]", got)
	}
	if srv.updated.Resource.Plan != kvv1.KVPlan_KV_PLAN_MEDIUM {
		t.Errorf("plan = %v", srv.updated.Resource.Plan)
	}
}

func TestUpdate_DisplayNameNeedsNoConfirmation(t *testing.T) {
	// Arrange
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	// Act
	err := execKVCommand(t, f, out, scope("kv", "update", kvID, "--display-name", "Sessions")...)

	// Assert
	if err != nil || srv.updated == nil || srv.updated.UpdateMask.Paths[0] != "display_name" {
		t.Errorf("err=%v updated=%v", err, srv.updated)
	}
}

func TestUpdate_WithoutAnySettingFlagFails(t *testing.T) {
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	if err := execKVCommand(t, f, out, scope("kv", "update", kvID)...); err == nil || srv.updated != nil {
		t.Errorf("err=%v updated=%v, want an error and no RPC", err, srv.updated)
	}
}

// The actions that drop the contents refuse to run unattended without --yes, and say why.
func TestDestructiveCommands_AreNotRunWithoutConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		ran  func(*fakeKVServer) bool
	}{
		{"delete", scope("kv", "delete", kvID), func(s *fakeKVServer) bool { return s.deleted != nil }},
		{"stop", scope("kv", "stop", kvID), func(s *fakeKVServer) bool { return s.stopped != nil }},
		{"rotate", scope("kv", "credentials", "rotate", kvID), func(s *fakeKVServer) bool { return s.rotated != nil }},
		{"plan change", scope("kv", "update", kvID, "--plan", "small"), func(s *fakeKVServer) bool { return s.updated != nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			srv := &fakeKVServer{}
			f, out := newTestFactory(t, srv)

			// Act
			err := execKVCommand(t, f, out, tc.args...)

			// Assert
			if tc.ran(srv) {
				t.Fatalf("the RPC ran without confirmation (err=%v)", err)
			}
		})
	}
}

func TestDelete_WarnsAndListsReferencingConfigRevisions(t *testing.T) {
	// Arrange
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	// Act
	err := execKVCommand(t, f, out, scope("kv", "delete", "cache", "--yes")...)

	// Assert
	if err != nil || srv.deleted == nil || srv.deleted.KvStoreId != kvID {
		t.Fatalf("err=%v deleted=%v", err, srv.deleted)
	}
	if !strings.Contains(out.String(), "cfg-7") {
		t.Errorf("output lacks the referencing ConfigRevision: %q", out)
	}
}

func TestStopAndStart_CallTheirRPCs(t *testing.T) {
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	if err := execKVCommand(t, f, out, scope("kv", "stop", kvID, "--yes")...); err != nil || srv.stopped == nil {
		t.Errorf("stop: err=%v stopped=%v", err, srv.stopped)
	}
	if err := execKVCommand(t, f, out, scope("kv", "start", kvID)...); err != nil || srv.started == nil {
		t.Errorf("start: err=%v started=%v", err, srv.started)
	}
}

func TestConnection_ShowsTheURIWithoutAPassword(t *testing.T) {
	f, out := newTestFactory(t, &fakeKVServer{})

	err := execKVCommand(t, f, out, scope("kv", "connection", kvID)...)

	if err != nil || !strings.Contains(out.String(), "rediss://app@kv-1:6379") || strings.Contains(out.String(), "s3cret") {
		t.Errorf("err=%v out=%q", err, out)
	}
}

func TestCredentialsRead_PrintsThePassword(t *testing.T) {
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	err := execKVCommand(t, f, out, scope("kv", "credentials", "read", kvID)...)

	if err != nil || srv.read == nil || !strings.Contains(out.String(), "s3cret") {
		t.Errorf("err=%v out=%q", err, out)
	}
}

func TestCredentialsRotate_ListsReferencingConfigRevisions(t *testing.T) {
	srv := &fakeKVServer{}
	f, out := newTestFactory(t, srv)

	err := execKVCommand(t, f, out, scope("kv", "credentials", "rotate", kvID, "--yes")...)

	if err != nil || srv.rotated == nil || !strings.Contains(out.String(), "cfg-9") {
		t.Errorf("err=%v out=%q", err, out)
	}
}

func TestGet_SurfacesAnAuthorizationDenial(t *testing.T) {
	srv := &deniedKVServer{}
	f, out := newTestFactory(t, srv)

	err := execKVCommand(t, f, out, scope("kv", "get", kvID)...)

	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Errorf("err = %v, want a permission error", err)
	}
}

type deniedKVServer struct {
	kvv1.UnimplementedKVServiceServer
}

func (deniedKVServer) GetKVStore(context.Context, *kvv1.GetKVStoreRequest) (*kvv1.KVStore, error) {
	return nil, status.Error(codes.PermissionDenied, "denied")
}
