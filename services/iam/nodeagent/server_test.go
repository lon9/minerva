package nodeagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

// fakeBackend is a stand-in for the real IAM Authz gRPC client
// (iamv1.IamAuthzServiceClient), so Server's forwarding logic can be tested
// without a running IAM Authz process.
type fakeBackend struct {
	checkPermissionFn              func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error)
	checkPermissionsFn             func(*iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error)
	checkPermissionForPrincipalsFn func(*iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error)
	listEffectivePermissionFn      func(*iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error)

	checkPermissionCalls              int
	checkPermissionsCalls             []*iamv1.CheckPermissionsRequest
	checkPermissionForPrincipalsCalls []*iamv1.CheckPermissionForPrincipalsRequest
	listCalls                         int
}

func (f *fakeBackend) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.checkPermissionCalls++
	return f.checkPermissionFn(in)
}

func (f *fakeBackend) CheckPermissions(_ context.Context, in *iamv1.CheckPermissionsRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionsResponse, error) {
	f.checkPermissionsCalls = append(f.checkPermissionsCalls, in)
	return f.checkPermissionsFn(in)
}

func (f *fakeBackend) CheckPermissionForPrincipals(_ context.Context, in *iamv1.CheckPermissionForPrincipalsRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
	f.checkPermissionForPrincipalsCalls = append(f.checkPermissionForPrincipalsCalls, in)
	return f.checkPermissionForPrincipalsFn(in)
}

func (f *fakeBackend) ListEffectivePermissions(_ context.Context, in *iamv1.ListEffectivePermissionsRequest, _ ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	f.listCalls++
	return f.listEffectivePermissionFn(in)
}

func principal() *iamv1.Principal {
	return &iamv1.Principal{
		PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER,
		PrincipalId:   "user-1",
	}
}

func TestServer_CheckPermission_cacheHit_doesNotCallBackend(t *testing.T) {
	// Arrange: pre-warm L1 via a first (miss) call, then reset the backend's call count
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
	}
	cache := nodeagent.NewCache(10, time.Minute)
	s := nodeagent.NewServer(backend, cache)
	req := &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy"}

	// Act
	first, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))
	if err != nil {
		t.Fatalf("unexpected error on first call: %v", err)
	}
	second, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("unexpected error on second call: %v", err)
	}
	if !first.Allowed || !second.Allowed {
		t.Fatalf("expected both calls to return allowed=true")
	}
	if backend.checkPermissionCalls != 1 {
		t.Fatalf("expected backend to be called exactly once (2nd call should hit L1), got %d calls", backend.checkPermissionCalls)
	}
}

func TestServer_CheckPermission_cacheMiss_forwardsToBackend(t *testing.T) {
	// Arrange
	backend := &fakeBackend{
		checkPermissionFn: func(in *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: in.PermissionKey == "application.deploy"}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))

	// Act
	resp, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy",
	}))

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Allowed {
		t.Fatalf("expected allowed=true")
	}
	if backend.checkPermissionCalls != 1 {
		t.Fatalf("expected exactly 1 backend call, got %d", backend.checkPermissionCalls)
	}
}

func TestServer_CheckPermission_backendError_propagates(t *testing.T) {
	// Arrange: fail-closed - Node Agent must surface backend errors, not swallow them
	wantErr := errors.New("iam authz unreachable")
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return nil, wantErr
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))

	// Act
	_, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy",
	}))

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected wrapped backend error, got %v", err)
	}
}

func TestServer_CheckPermissions_partialHit_onlyForwardsMissingKeys(t *testing.T) {
	// Arrange: warm L1 for "a" only, via a direct CheckPermission call
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
		checkPermissionsFn: func(in *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			allowed := make(map[string]bool, len(in.PermissionKeys))
			for _, k := range in.PermissionKeys {
				allowed[k] = k == "b"
			}
			return &iamv1.CheckPermissionsResponse{Allowed: allowed}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	ctx := context.Background()
	if _, err := s.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "a"})); err != nil {
		t.Fatalf("unexpected error warming cache: %v", err)
	}

	// Act
	resp, err := s.CheckPermissions(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionsRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKeys: []string{"a", "b", "c"},
	}))

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]bool{"a": true, "b": true, "c": false}
	for k, v := range want {
		if resp.Allowed[k] != v {
			t.Fatalf("key %q: expected %v, got %v", k, v, resp.Allowed[k])
		}
	}
	if len(backend.checkPermissionsCalls) != 1 {
		t.Fatalf("expected exactly 1 batch forward, got %d", len(backend.checkPermissionsCalls))
	}
	gotKeys := backend.checkPermissionsCalls[0].PermissionKeys
	if len(gotKeys) != 2 {
		t.Fatalf("expected only the 2 missing keys forwarded, got %v", gotKeys)
	}
	forwarded := map[string]bool{}
	for _, k := range gotKeys {
		forwarded[k] = true
	}
	if !forwarded["b"] || !forwarded["c"] || forwarded["a"] {
		t.Fatalf("expected forwarded keys {b, c} only (a was cached), got %v", gotKeys)
	}
}

func TestServer_CheckPermissions_allHit_doesNotCallBackend(t *testing.T) {
	// Arrange
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
		checkPermissionsFn: func(*iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			t.Fatalf("backend CheckPermissions should not be called when all keys are cached")
			return nil, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	ctx := context.Background()
	for _, k := range []string{"a", "b"} {
		if _, err := s.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: k})); err != nil {
			t.Fatalf("unexpected error warming cache: %v", err)
		}
	}

	// Act
	resp, err := s.CheckPermissions(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionsRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKeys: []string{"a", "b"},
	}))

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Allowed["a"] || !resp.Allowed["b"] {
		t.Fatalf("expected both cached keys allowed=true, got %v", resp.Allowed)
	}
}

func TestServer_CheckPermissions_backendError_propagates(t *testing.T) {
	// Arrange
	wantErr := errors.New("iam authz unreachable")
	backend := &fakeBackend{
		checkPermissionsFn: func(*iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			return nil, wantErr
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))

	// Act
	_, err := s.CheckPermissions(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionsRequest{
		ProjectId: "project-1", Principal: principal(), PermissionKeys: []string{"a"},
	}))

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected wrapped backend error, got %v", err)
	}
}

func principalN(id string) *iamv1.Principal {
	return &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: id}
}

func TestServer_CheckPermissionForPrincipals_partialHit_onlyForwardsMissingPrincipals(t *testing.T) {
	// Arrange: warm L1 for user-a only (same permission_key), via a direct
	// CheckPermission call.
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
		checkPermissionForPrincipalsFn: func(in *iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
			allowed := make(map[string]bool, len(in.Principals))
			for _, p := range in.Principals {
				allowed[p.PrincipalId] = p.PrincipalId == "user-b"
			}
			return &iamv1.CheckPermissionForPrincipalsResponse{Allowed: allowed}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	ctx := context.Background()
	if _, err := s.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{
		ProjectId: "project-1", Principal: principalN("user-a"), PermissionKey: "notif.receive",
	})); err != nil {
		t.Fatalf("unexpected error warming cache: %v", err)
	}

	// Act
	resp, err := s.CheckPermissionForPrincipals(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId:     "project-1",
		Principals:    []*iamv1.Principal{principalN("user-a"), principalN("user-b"), principalN("user-c")},
		PermissionKey: "notif.receive",
	}))

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]bool{"user-a": true, "user-b": true, "user-c": false}
	for k, v := range want {
		if resp.Allowed[k] != v {
			t.Fatalf("principal %q: expected %v, got %v", k, v, resp.Allowed[k])
		}
	}
	if len(backend.checkPermissionForPrincipalsCalls) != 1 {
		t.Fatalf("expected exactly 1 batch forward, got %d", len(backend.checkPermissionForPrincipalsCalls))
	}
	gotIDs := map[string]bool{}
	for _, p := range backend.checkPermissionForPrincipalsCalls[0].Principals {
		gotIDs[p.PrincipalId] = true
	}
	if len(gotIDs) != 2 || !gotIDs["user-b"] || !gotIDs["user-c"] || gotIDs["user-a"] {
		t.Fatalf("expected forwarded principals {user-b, user-c} only (user-a was cached), got %v", gotIDs)
	}
}

func TestServer_CheckPermissionForPrincipals_allHit_doesNotCallBackend(t *testing.T) {
	// Arrange
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: true}, nil
		},
		checkPermissionForPrincipalsFn: func(*iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
			t.Fatalf("backend CheckPermissionForPrincipals should not be called when every principal is cached")
			return nil, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	ctx := context.Background()
	for _, id := range []string{"user-a", "user-b"} {
		if _, err := s.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{
			ProjectId: "project-1", Principal: principalN(id), PermissionKey: "notif.receive",
		})); err != nil {
			t.Fatalf("unexpected error warming cache: %v", err)
		}
	}

	// Act
	resp, err := s.CheckPermissionForPrincipals(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId:     "project-1",
		Principals:    []*iamv1.Principal{principalN("user-a"), principalN("user-b")},
		PermissionKey: "notif.receive",
	}))

	// Assert
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Allowed["user-a"] || !resp.Allowed["user-b"] {
		t.Fatalf("expected both cached principals allowed=true, got %v", resp.Allowed)
	}
}

func TestServer_CheckPermissionForPrincipals_backendError_propagates(t *testing.T) {
	// Arrange
	wantErr := errors.New("iam authz unreachable")
	backend := &fakeBackend{
		checkPermissionForPrincipalsFn: func(*iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
			return nil, wantErr
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))

	// Act
	_, err := s.CheckPermissionForPrincipals(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId:     "project-1",
		Principals:    []*iamv1.Principal{principalN("user-a")},
		PermissionKey: "notif.receive",
	}))

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected wrapped backend error, got %v", err)
	}
}

func TestServer_ListEffectivePermissions_alwaysForwardsToBackend(t *testing.T) {
	// Arrange: design doc 6.5 - L1 only caches resolved (permission_key -> bool)
	// CheckPermission-shaped decisions, never the list-all endpoint.
	backend := &fakeBackend{
		listEffectivePermissionFn: func(*iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error) {
			return &iamv1.ListEffectivePermissionsResponse{PermissionKeys: []string{"application.deploy"}}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	req := &iamv1.ListEffectivePermissionsRequest{ProjectId: "project-1", Principal: principal()}

	// Act
	if _, err := s.ListEffectivePermissions(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("unexpected error on first call: %v", err)
	}
	if _, err := s.ListEffectivePermissions(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("unexpected error on second call: %v", err)
	}

	// Assert
	if backend.listCalls != 2 {
		t.Fatalf("expected every call to forward to backend uncached, got %d calls", backend.listCalls)
	}
}

// A decision for a user's MCP client is not the user's own decision: a removed
// client is denied while the user is not (ADR-0169).
func TestServer_CheckPermission_cachesEachMCPClientApart(t *testing.T) {
	backend := &fakeBackend{checkPermissionFn: func(req *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
		return &iamv1.CheckPermissionResponse{Allowed: req.GetClientId() == ""}, nil
	}}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u-1"}
	check := func(clientID string) bool {
		resp, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), &iamv1.CheckPermissionRequest{
			ProjectId: "p-1", Principal: principal, PermissionKey: "function.functions.invoke", ClientId: clientID,
		}))
		if err != nil {
			t.Fatalf("CheckPermission: %v", err)
		}
		return resp.GetAllowed()
	}

	if !check("") || check("c-1") || !check("") {
		t.Fatal("the user's and the client's decisions were shared")
	}
	if backend.checkPermissionCalls != 2 {
		t.Errorf("backend calls = %d, want 2", backend.checkPermissionCalls)
	}
}
