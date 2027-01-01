package nodeagent_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

// ADR-0100: L1 caches the deny reason with the decision, so a service that is
// not enabled keeps answering "service not enabled" (not "permission denied")
// without a round trip to IAM Authz.

func TestServer_CheckPermission_cachesTheDenyReasonAlongWithTheDecision(t *testing.T) {
	// Arrange
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: false, DenyReason: iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	req := &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "storage.buckets.create"}

	// Act
	first, err1 := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))
	second, err2 := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("errors: %v, %v", err1, err2)
	}
	if first.GetDenyReason() != iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED || second.GetDenyReason() != iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED {
		t.Errorf("reasons = %v, %v, want SERVICE_NOT_ENABLED both times", first.GetDenyReason(), second.GetDenyReason())
	}
	if backend.checkPermissionCalls != 1 {
		t.Errorf("backend called %d times, want 1 (the second answer must come from L1)", backend.checkPermissionCalls)
	}
}

func TestServer_CheckPermission_aDenialLearnedFromABatchHasNoKnownReasonSoItIsForwarded(t *testing.T) {
	// Arrange: CheckPermissions only returns bool, so the denial it caches has
	// no reason. A later single CheckPermission must not answer it from L1 as a
	// plain permission denial, or "service not enabled" would be lost.
	backend := &fakeBackend{
		checkPermissionsFn: func(*iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
			return &iamv1.CheckPermissionsResponse{Allowed: map[string]bool{"storage.buckets.create": false}}, nil
		},
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: false, DenyReason: iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	ctx := context.Background()
	if _, err := s.CheckPermissions(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionsRequest{ProjectId: "project-1", Principal: principal(), PermissionKeys: []string{"storage.buckets.create"}})); err != nil {
		t.Fatalf("CheckPermissions: %v", err)
	}

	// Act
	got, err := s.CheckPermission(connecttest.WithRequest(t, ctx, &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "storage.buckets.create"}))

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if backend.checkPermissionCalls != 1 {
		t.Errorf("backend CheckPermission called %d times, want 1 (a reason-less denial must be forwarded)", backend.checkPermissionCalls)
	}
	if got.GetDenyReason() != iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED {
		t.Errorf("reason = %v, want SERVICE_NOT_ENABLED", got.GetDenyReason())
	}
}

func TestServer_CheckPermission_aPlainDenialWithoutAReasonIsStillServedFromL1(t *testing.T) {
	// Arrange: a backend that denies without naming a reason is cached as a
	// permission denial, so a repeated denied check does not hammer IAM Authz.
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: false}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	req := &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "application.deploy"}

	// Act
	_, _ = s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))
	second, err := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission: %v", err)
	}
	if second.GetAllowed() {
		t.Error("a cached denial turned into an allow")
	}
	if backend.checkPermissionCalls != 1 {
		t.Errorf("backend called %d times, want 1", backend.checkPermissionCalls)
	}
}

func TestServer_CheckPermission_servesTheServiceIDOfAServiceNotEnabledDenialFromL1(t *testing.T) {
	// Arrange
	backend := &fakeBackend{
		checkPermissionFn: func(*iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: false, DenyReason: iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED, ServiceId: "workloadobs"}, nil
		},
	}
	s := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))
	req := &iamv1.CheckPermissionRequest{ProjectId: "project-1", Principal: principal(), PermissionKey: "workloadobs.logs.read"}

	// Act
	_, err1 := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))
	second, err2 := s.CheckPermission(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("errors: %v, %v", err1, err2)
	}
	if second.GetServiceId() != "workloadobs" {
		t.Errorf("ServiceId from L1 = %q, want workloadobs", second.GetServiceId())
	}
	if backend.checkPermissionCalls != 1 {
		t.Errorf("backend called %d times, want 1", backend.checkPermissionCalls)
	}
}
