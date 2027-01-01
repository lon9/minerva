package main

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/cmd/internal/cmdtest"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// TestDialIAMPlatformAdmin_RecordsClientSpan proves dialIAMPlatformAdmin's
// connection carries an OTel client StatsHandler (design doc 4/5章): without
// it, CreateProject's GrantProjectAdminRole call would be invisible in
// traces even though the server side is instrumented, breaking the
// cross-service trace at this hop.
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

// TestDialOrganizationPlatformAdmin_RecordsClientSpan mirrors
// TestDialIAMPlatformAdmin_RecordsClientSpan for
// dialOrganizationPlatformAdmin.
func TestDialOrganizationPlatformAdmin_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := cmdtest.InstallInMemoryTracerProvider(t)
	addr := cmdtest.StartOrganizationPlatformAdminServer(t)
	tokenURL := cmdtest.TokenURL(t)

	client, err := dialOrganizationPlatformAdmin(config{
		OrganizationPlatformAdminAddr: addr,
		HydraClientID:                 "client-id",
		HydraClientSecret:             "client-secret",
		HydraTokenURL:                 tokenURL,
	})
	if err != nil {
		t.Fatalf("dialOrganizationPlatformAdmin: %v", err)
	}

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.CheckMembership(ctx, &organizationv1.CheckMembershipRequest{}); err != nil {
		t.Fatalf("CheckMembership: %v", err)
	}

	// Assert
	if got := cmdtest.CountClientSpans(exporter); got == 0 {
		t.Fatal("expected at least one client span recorded for the CheckMembership call, got none")
	}
}

// TestDialServiceOperator_RecordsClientSpan proves dialServiceOperator's
// connection carries an OTel client StatsHandler: without it,
// EnableService's DescribeCatalog/OnProjectServiceEnabled calls to a target
// service would be invisible in traces even though the server side is
// instrumented.
func TestDialServiceOperator_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := cmdtest.InstallInMemoryTracerProvider(t)
	addr := cmdtest.StartServiceOperatorServer(t)
	tokenURL := cmdtest.TokenURL(t)

	client, err := dialServiceOperator(context.Background(), config{
		HydraClientID:     "client-id",
		HydraClientSecret: "client-secret",
		HydraTokenURL:     tokenURL,
	}, addr)
	if err != nil {
		t.Fatalf("dialServiceOperator: %v", err)
	}

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.DescribeCatalog(ctx, &serviceoperatorv1.DescribeCatalogRequest{}); err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}

	// Assert
	if got := cmdtest.CountClientSpans(exporter); got == 0 {
		t.Fatal("expected at least one client span recorded for the DescribeCatalog call, got none")
	}
}
