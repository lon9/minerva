package main

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/cmd/internal/cmdtest"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// The Hydra Client Credentials Grant/PerRPCCredentials plumbing
// dialIAMPlatformAdmin/dialIAMAdmin use (audience=minerva-gateway,
// notification-worker's own registered trusted ServiceAccount) now lives in
// pkg/svcauth, which has its own tests; this package no longer hand-rolls
// it. TestDialIAMPlatformAdmin_RecordsClientSpan/TestDialIAMAdmin_RecordsClientSpan
// below cover these dialers' actual wiring against a real token endpoint.

func TestDialIAMPlatformAdmin(t *testing.T) {
	client, err := dialIAMPlatformAdmin(config{
		IAMPlatformAdminAddr: "localhost:8001",
		HydraClientID:        "client-id",
		HydraClientSecret:    "client-secret",
		HydraTokenURL:        "https://hydra.example/oauth2/token",
	})
	if err != nil {
		t.Fatalf("dialIAMPlatformAdmin: %v", err)
	}
	if client == nil {
		t.Fatal("dialIAMPlatformAdmin returned a nil client")
	}
}

// TestDialIAMPlatformAdmin_RecordsClientSpan proves dialIAMPlatformAdmin's
// connection carries an OTel client StatsHandler (design doc 4/5章): without
// it, notification-worker's fan-out lookups against IamPlatformAdminService
// (ListOperators et al.) would be invisible in traces even though the server
// side is instrumented, and CreateProject's cross-service trace would break
// at this hop.
func TestDialIAMPlatformAdmin_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := cmdtest.InstallInMemoryTracerProvider(t)
	addr := cmdtest.StartIAMPlatformAdminServer(t)
	tokenURL := cmdtest.TokenURL(t)

	client, err := dialIAMPlatformAdmin(config{
		IAMPlatformAdminAddr: addr,
		HydraClientID:        "client-id",
		HydraClientSecret:    "client-secret",
		HydraTokenURL:        tokenURL,
	})
	if err != nil {
		t.Fatalf("dialIAMPlatformAdmin: %v", err)
	}

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.ListOperators(ctx, &iamv1.ListOperatorsRequest{}); err != nil {
		t.Fatalf("ListOperators: %v", err)
	}

	// Assert
	if got := cmdtest.CountClientSpans(exporter); got == 0 {
		t.Fatal("expected at least one client span recorded for the ListOperators call, got none")
	}
}

// TestDialIAMAdmin_RecordsClientSpan mirrors
// TestDialIAMPlatformAdmin_RecordsClientSpan for dialIAMAdmin, the other
// outbound connection notification-worker's fan-out uses (ListRoleBindings/
// ListGroupMembers against the tenant-facing IamAdminService).
func TestDialIAMAdmin_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := cmdtest.InstallInMemoryTracerProvider(t)
	addr := cmdtest.StartIAMAdminServer(t)
	tokenURL := cmdtest.TokenURL(t)

	client, err := dialIAMAdmin(config{
		IAMAdminAddr:      addr,
		HydraClientID:     "client-id",
		HydraClientSecret: "client-secret",
		HydraTokenURL:     tokenURL,
	})
	if err != nil {
		t.Fatalf("dialIAMAdmin: %v", err)
	}

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.GetCurrentUser(ctx, &iamv1.GetCurrentUserRequest{}); err != nil {
		t.Fatalf("GetCurrentUser: %v", err)
	}

	// Assert
	if got := cmdtest.CountClientSpans(exporter); got == 0 {
		t.Fatal("expected at least one client span recorded for the GetCurrentUser call, got none")
	}
}
